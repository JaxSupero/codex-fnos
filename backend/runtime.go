package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const release = "0.180.0"
const archiveURL = "https://registry.npmjs.org/@openai/codex/-/codex-0.180.0-linux-x64.tgz"
const archiveSHA512 = "27834356eb39a264c22bea2737e6bc28551c5e63f675d737141fc53e292b1907c8539789c8c67fe60bb96efa78f7ef696dbbf1d98c0ee950ccaa64fe6ab73242"
const archiveSize int64 = 163489578
const runtimePrefix = "package/vendor/x86_64-unknown-linux-musl/"

var required = []string{"bin/codex", "bin/codex-code-mode-host", "codex-path/rg", "codex-resources/bwrap", "codex-package.json"}

func installRuntime(ctx context.Context, runtimeParent string) error {
	stage, err := os.MkdirTemp(runtimeParent, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	file, err := os.CreateTemp(stage, "archive-")
	if err != nil {
		return err
	}
	defer file.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, archiveURL, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 12 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("官方 npm 下载返回 HTTP %d", resp.StatusCode)
	}
	sum := sha512.New()
	n, err := io.Copy(io.MultiWriter(file, sum), io.LimitReader(resp.Body, archiveSize+1))
	if err != nil {
		return err
	}
	if n != archiveSize || hex.EncodeToString(sum.Sum(nil)) != archiveSHA512 {
		return fmt.Errorf("官方归档完整性校验未通过")
	}
	if _, err = file.Seek(0, 0); err != nil {
		return err
	}
	output := filepath.Join(stage, "runtime")
	if err = unpack(file, output); err != nil {
		return err
	}
	verCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(verCtx, filepath.Join(output, "bin", "codex"), "--version")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + stage, "CODEX_HOME=" + stage}
	result, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(result)) != "codex-cli "+release {
		return fmt.Errorf("Codex 二进制无法在当前平台运行或版本校验失败")
	}
	return os.Rename(output, filepath.Join(runtimeParent, release))
}

func unpack(input io.Reader, output string) error {
	gz, err := gzip.NewReader(input)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	files := map[string]bool{}
	for _, p := range required {
		files[runtimePrefix+p] = false
	}
	for {
		ent, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		seen, wanted := files[ent.Name]
		if !wanted {
			continue
		}
		if seen || ent.Typeflag != tar.TypeReg || ent.Size < 1 || ent.Size > 512<<20 {
			return fmt.Errorf("归档成员不符合预期")
		}
		rel := strings.TrimPrefix(ent.Name, runtimePrefix)
		dst := filepath.Join(output, rel)
		if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		perm := os.FileMode(0700)
		if rel == "codex-package.json" {
			perm = 0600
		}
		f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return err
		}
		_, writeErr := io.Copy(f, tr)
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
		files[ent.Name] = true
	}
	for _, done := range files {
		if !done {
			return fmt.Errorf("官方归档缺少必要文件")
		}
	}
	return nil
}
