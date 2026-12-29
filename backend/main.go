package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func run() error {
	if os.Geteuid() == 0 {
		return errors.New("控制台不得以 root 运行")
	}
	syscall.Umask(0077)
	dest, base := os.Getenv("TRIM_APPDEST"), os.Getenv("TRIM_PKGVAR")
	if !filepath.IsAbs(dest) || !filepath.IsAbs(base) {
		return errors.New("缺少飞牛应用目录配置")
	}
	data := filepath.Join(base, "console-data")
	for _, p := range []string{data, filepath.Join(data, "users"), filepath.Join(data, "runtime")} {
		if err := privateDir(p); err != nil {
			return err
		}
	}
	lock, err := os.OpenFile(filepath.Join(data, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("控制台实例已运行: %w", err)
	}
	path := filepath.Join(dest, "app.sock")
	if st, e := os.Lstat(path); e == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return errors.New("网关路径不是 Unix Socket")
		}
		probe, e := net.DialTimeout("unix", path, time.Second)
		if e == nil {
			probe.Close()
			return errors.New("网关套接字已有监听者")
		}
		if !errors.Is(e, syscall.ECONNREFUSED) {
			return e
		}
		if e = os.Remove(path); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer ln.Close()
	if err = os.Chmod(path, 0660); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	a := &console{ctx: ctx, data: data, assets: filepath.Join(dest, "ui", "console")}
	httpd := &http.Server{Handler: a, ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	stopped := make(chan error, 1)
	go func() { stopped <- httpd.Serve(ln) }()
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
	}
	a.mu.Lock()
	s := a.current
	a.mu.Unlock()
	if s != nil {
		s.stop()
	}
	shutdown, done := context.WithTimeout(context.Background(), 3*time.Second)
	defer done()
	err = httpd.Shutdown(shutdown)
	a.chats.stopAll()
	return err
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
