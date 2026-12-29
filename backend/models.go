package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Only the projected public fields may go to the UI or chat history.
type modelProfile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
}
type storedProfile struct {
	modelProfile
	Sealed string `json:"sealed,omitempty"`
}
type modelStore struct {
	Rev      uint64          `json:"rev"`
	Active   string          `json:"active"`
	Profiles []storedProfile `json:"profiles"`
}
type modelInput struct {
	ID      string `json:"id"`
	Rev     uint64 `json:"rev"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	APIKey  string `json:"apiKey"`
	NoKey   bool   `json:"noKey"`
}

var (
	endpointPath  = regexp.MustCompile(`^(/[A-Za-z0-9._~+@-]+)*$`)
	endpointHost  = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$`)
	modelName     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9./_:@+-]{0,191}$`)
	errModelStore = errors.New("无法读取模型设置，请检查应用数据目录。为避免误发，未切换服务。")
	errProfileKey = errors.New("无法使用已保存的 API Key，请重新填写并保存。")
)

func canonicalBase(raw string, withKey bool) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	invalid := errors.New("请输入服务的 API 根地址，例如 https://example.com/v1，不要包含凭据、查询参数或具体接口")
	if len(raw) == 0 || len(raw) > 512 || strings.ContainsAny(raw, "?#%\\ \t\n\r") {
		return "", invalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || u.Opaque != "" || strings.HasSuffix(u.Host, ":") || !endpointPath.MatchString(u.Path) {
		return "", invalid
	}
	if u.Port() != "" {
		if n, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || n == 0 {
			return "", invalid
		}
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return "", invalid
		}
	}
	path := strings.ToLower(u.Path)
	if strings.HasSuffix(path, "/chat/completions") {
		return "", errors.New("当前 Codex 需要 Responses API，不支持仅提供 Chat Completions 的服务")
	}
	if strings.HasSuffix(path, "/responses") || strings.HasSuffix(path, "/models") {
		return "", invalid
	}
	ip, e := netip.ParseAddr(u.Hostname())
	ip = ip.Unmap()
	if e != nil && (!endpointHost.MatchString(u.Hostname()) || strings.Contains(u.Hostname(), "..") || strings.Contains(u.Host, "[")) {
		return "", invalid
	}
	if e == nil && (ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()) {
		return "", invalid
	}
	// HTTPS for remote services. Allow local, non-authenticated LAN inference as well.
	if u.Scheme != "https" && !(u.Scheme == "http" && (ip.IsLoopback() || (ip.IsPrivate() && !withKey))) {
		return "", errors.New("请使用 HTTPS。HTTP 仅限本机回环地址或免密的内网 IP。")
	}
	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}
func validProfile(p modelProfile, withKey bool) error {
	if !chatHandle.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" || utf8.RuneCountInString(p.Name) > 40 || strings.IndexFunc(p.Name, unicode.IsControl) >= 0 {
		return errors.New("请输入 1–40 个字符的配置名称")
	}
	if !modelName.MatchString(p.Model) {
		return errors.New("请填写有效的模型 ID，例如 provider/model-name")
	}
	if !slices.Contains([]string{"", "low", "medium", "high", "xhigh"}, p.Effort) {
		return errors.New("不支持此推理强度")
	}
	base, err := canonicalBase(p.BaseURL, withKey)
	if err != nil {
		return err
	}
	if base != p.BaseURL {
		return errors.New("请使用规范的服务地址")
	}
	return nil
}
func modelFile(home string) string { return filepath.Join(filepath.Dir(home), "models.json") }
func readModels(home string) (modelStore, error) {
	var db modelStore
	err := readPrivateJSON(modelFile(home), 256<<10, &db)
	if os.IsNotExist(err) {
		return modelStore{}, nil
	}
	if err != nil || db.Rev == 0 || len(db.Profiles) > 12 {
		return modelStore{}, errModelStore
	}
	seen := map[string]bool{}
	for _, p := range db.Profiles {
		if seen[p.ID] || validProfile(p.modelProfile, p.Sealed != "") != nil {
			return modelStore{}, errModelStore
		}
		seen[p.ID] = true
	}
	if db.Active != "" && !seen[db.Active] {
		return modelStore{}, errModelStore
	}
	return db, nil
}
func (db modelStore) index(id string) int {
	return slices.IndexFunc(db.Profiles, func(p storedProfile) bool { return p.ID == id })
}
func (db modelStore) public() any {
	type visible struct {
		modelProfile
		HasKey bool `json:"hasKey"`
	}
	list := make([]visible, 0, len(db.Profiles))
	for _, p := range db.Profiles {
		list = append(list, visible{p.modelProfile, p.Sealed != ""})
	}
	return map[string]any{"active": db.Active, "rev": db.Rev, "profiles": list}
}

// The key and ciphertext are private to the package user. This protects a
// stray settings export, not a compromise of the NAS or a full data backup.
func profileAEAD(home string, create bool) (cipher.AEAD, error) {
	path := filepath.Join(filepath.Dir(home), "models.key")
	st, err := os.Lstat(path)
	if os.IsNotExist(err) && create {
		var b [32]byte
		if _, err = rand.Read(b[:]); err != nil {
			return nil, errProfileKey
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, errProfileKey
		}
		_, err = f.Write(b[:])
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err != nil || closeErr != nil {
			return nil, errProfileKey
		}
		return profileAEAD(home, false)
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() != 32 {
		return nil, errProfileKey
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) != 32 {
		return nil, errProfileKey
	}
	block, err := aes.NewCipher(b)
	if err != nil {
		return nil, errProfileKey
	}
	return cipher.NewGCM(block)
}
func (p modelProfile) binding(uid string) []byte {
	return []byte("codex-nas/models/v1\x00" + uid + "\x00" + p.ID + "\x00" + p.BaseURL + "\x00" + p.Model)
}
func (p modelProfile) sealKey(home, uid, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	if len(key) > 4096 || strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return "", errors.New("API Key 不能包含空格或换行，最多 4096 字节")
	}
	box, err := profileAEAD(home, true)
	if err != nil {
		return "", errProfileKey
	}
	nonce := make([]byte, box.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", errProfileKey
	}
	return base64.RawStdEncoding.EncodeToString(box.Seal(nonce, nonce, []byte(key), p.binding(uid))), nil
}
func (p storedProfile) openKey(home, uid string) (string, error) {
	if p.Sealed == "" {
		return "", nil
	}
	box, err := profileAEAD(home, false)
	if err != nil {
		return "", errProfileKey
	}
	buf, err := base64.RawStdEncoding.DecodeString(p.Sealed)
	if err != nil || len(buf) < box.NonceSize()+box.Overhead() {
		return "", errProfileKey
	}
	n := box.NonceSize()
	plain, err := box.Open(nil, buf[:n], buf[n:], p.binding(uid))
	if err != nil {
		return "", errProfileKey
	}
	return string(plain), nil
}
func (db *modelStore) upsert(uid, home string, in modelInput) error {
	pos := db.index(in.ID)
	if in.ID != "" && pos < 0 {
		return errors.New("该模型配置不存在，请刷新设置")
	}
	if pos < 0 && len(db.Profiles) >= 12 {
		return errors.New("最多保存 12 个第三方模型配置")
	}
	if in.NoKey && in.APIKey != "" {
		return errors.New("免密配置不能同时填写 API Key")
	}
	var old storedProfile
	if pos >= 0 {
		old = db.Profiles[pos]
	}
	key := strings.TrimSpace(in.APIKey)
	base, err := canonicalBase(in.BaseURL, !in.NoKey)
	if err != nil {
		return err
	}
	profile := modelProfile{Name: strings.TrimSpace(in.Name), BaseURL: base, Model: strings.TrimSpace(in.Model), Effort: in.Effort, ID: old.ID}
	// Route changes get a fresh history namespace. A stored key is never
	// automatically sent to a changed URL, even if the hostname is the same.
	if pos < 0 || base != old.BaseURL || profile.Model != old.Model {
		var id [16]byte
		if _, err = rand.Read(id[:]); err != nil {
			return errModelStore
		}
		profile.ID = hex.EncodeToString(id[:])
	}
	if err = validProfile(profile, !in.NoKey); err != nil {
		return err
	}
	if key == "" && !in.NoKey {
		if pos < 0 || base != old.BaseURL || old.Sealed == "" {
			return errors.New("请填写该服务的 API Key，或明确选择免密；地址改变时须重新输入密钥")
		}
		key, err = old.openKey(home, uid)
		if err != nil {
			return err
		}
	}
	for i, p := range db.Profiles {
		if i != pos && strings.EqualFold(p.Name, profile.Name) {
			return errors.New("配置名称重复，请使用其他名称")
		}
	}
	sealed, err := profile.sealKey(home, uid, key)
	if err != nil {
		return err
	}
	item := storedProfile{profile, sealed}
	if pos < 0 {
		db.Profiles = append(db.Profiles, item)
	} else {
		db.Profiles[pos] = item
	}
	db.Active = item.ID
	return nil
}

func (a *console) modelAPI(w http.ResponseWriter, r *http.Request, uid, route string) {
	var in modelInput
	if !decode(w, r, &in) {
		return
	}
	home, _, err := a.userPaths(uid)
	if err != nil {
		issue(w, 500, "无法准备私有目录")
		return
	}
	a.activityMu.Lock()
	defer a.activityMu.Unlock()
	db, err := readModels(home)
	if err != nil {
		issue(w, 500, err.Error())
		return
	}
	if in.Rev != db.Rev {
		issue(w, 409, "模型配置已在其他页面更改，请刷新后重试")
		return
	}
	if a.workspaceBusy(uid, "") {
		issue(w, 409, "请先停止当前终端并等待网页回复结束，再更改模型设置")
		return
	}
	i := db.index(in.ID)
	switch {
	case r.Method == http.MethodDelete:
		if i < 0 {
			issue(w, 404, "未找到此模型配置")
			return
		}
		if db.Active == in.ID {
			db.Active = ""
		}
		db.Profiles = slices.Delete(db.Profiles, i, i+1)
	case route == "/api/models/select":
		if in.ID != "" && i < 0 {
			issue(w, 404, "请先保存模型配置")
			return
		}
		db.Active = in.ID
	default:
		if err = db.upsert(uid, home, in); err != nil {
			issue(w, 400, err.Error())
			return
		}
	}
	db.Rev++
	if err = writePrivateJSON(modelFile(home), db); err != nil {
		issue(w, 500, "保存模型设置失败，请检查数据盘")
		return
	}
	a.event(uid, "已更新模型设置")
	reply(w, 200, db.public())
}

// modelLaunch is short-lived and intentionally has no JSON representation of
// its key. Never use the user-supplied display name in flags or log messages.
type modelLaunch struct {
	profile modelProfile
	key     string
}

const providerEnv = "CODEX_NAS_PROVIDER_TOKEN"
const providerID = "nas_custom"

func (m modelLaunch) flags() []string {
	p := m.profile
	if p.ID == "" {
		return nil
	}
	// The validated URL, model and enum are data, never free-form TOML or shell.
	provider := `model_providers.` + providerID + `={name="Custom",base_url=` + strconv.Quote(p.BaseURL) + `,wire_api="responses",requires_openai_auth=false`
	if m.key != "" {
		provider += `,env_key="` + providerEnv + `"`
	}
	args := []string{"-c", `model_provider="` + providerID + `"`, "-c", "model=" + strconv.Quote(p.Model), "-c", provider + "}", "-c", `shell_environment_policy.exclude=["` + providerEnv + `"]`}
	if p.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(p.Effort))
	}
	return args
}
func (m modelLaunch) env(home, rt string) []string {
	env := codexEnv(home, rt)
	if m.profile.ID != "" && m.key != "" {
		env = append(env, providerEnv+"="+m.key)
	}
	return env
}
func prepareModel(home, uid, expected string) (modelLaunch, string, error) {
	var zero modelLaunch
	db, err := readModels(home)
	if err != nil {
		return zero, "", err
	}
	if db.Active != expected {
		return zero, "", errors.New("当前模型已变更，请刷新后确认服务再发送")
	}
	if db.Active == "" {
		return zero, home, nil
	}
	p := db.Profiles[db.index(db.Active)]
	k, err := p.openKey(home, uid)
	if err != nil {
		return zero, "", err
	}
	// Isolate third-party CLI history, config and auth from the default OpenAI
	// home and other providers. Switching back leaves the original files intact.
	dir := filepath.Join(filepath.Dir(home), "model-homes")
	sub := filepath.Join(dir, p.ID)
	for _, path := range []string{dir, sub, filepath.Join(sub, ".codex")} {
		if privateDir(path) != nil {
			return zero, "", errors.New("无法准备独立模型环境，请检查应用存储")
		}
	}
	return modelLaunch{p.modelProfile, k}, sub, nil
}
