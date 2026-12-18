package agent

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	zcodeGlobalPlan     = "account:zai-individual-coding-plan"
	zcodeChinaPlan      = "account:bigmodel-individual-coding-plan"
	minZCodeSecretBytes = 32
	maxZCodeSecretBytes = 4096
	maxZCodeTeamTargets = 3
)

type zcodeSecrets struct {
	v1    string
	v2Env string
}

type zcodeTeamTarget struct {
	organizationID string
	projectID      string
}

func (s quotaSource) zcode(ctx context.Context) (Quota, error) {
	dir := s.dir("ZCODE_HOME", ".zcode")
	if base := strings.TrimSpace(s.getenv("ZCODE_DATA_BASE_DIR")); base != "" {
		dir = filepath.Join(s.dir("ZCODE_DATA_BASE_DIR"), ".zcode")
	}
	if dir != "" {
		if host, key, configured, err := s.zcodeV2Login(dir); configured {
			if err != nil {
				// Allow explicit API key env vars to override OS-keychain-locked or
				// non-Coding-Plan v2 selections before surfacing the specific status.
				if errors.Is(err, ErrQuotaOSKeychain) || errors.Is(err, ErrQuotaNoPlan) {
					if envHost, envKey, ok := s.zcodeEnvLogin(); ok {
						return s.zcodeWeb(ctx, envHost, envKey)
					}
				}
				return Quota{}, err
			}
			return s.zcodeWeb(ctx, host, key)
		}
		var config struct {
			Model     json.RawMessage `json:"model"`
			Providers map[string]struct {
				Options struct {
					Key string `json:"apiKey"`
					URL string `json:"baseURL"`
				} `json:"options"`
			} `json:"provider"`
		}
		if saved, ok := quotaJSON[json.RawMessage](filepath.Join(dir, "cli", "config.json")); ok && json.Unmarshal(saved, &config) == nil {
			var model string
			if json.Unmarshal(config.Model, &model) != nil {
				var selection struct {
					Main string `json:"main"`
				}
				_ = json.Unmarshal(config.Model, &selection)
				model = selection.Main
			}
			if provider, _, ok := strings.Cut(model, "/"); ok {
				options := config.Providers[provider].Options
				if options.Key != "" {
					return s.zcodeWeb(ctx, zcodeQuotaHost(options.URL), options.Key)
				}
			}
		}
	}
	if host, key, ok := s.zcodeEnvLogin(); ok {
		return s.zcodeWeb(ctx, host, key)
	}
	return Quota{}, ErrQuotaUnavailable
}

func (s quotaSource) zcodeEnvLogin() (host, key string, ok bool) {
	if key := strings.TrimSpace(s.getenv("ZAI_CODING_PLAN_API_KEY")); key != "" {
		return "api.z.ai", key, true
	}
	if key := strings.TrimSpace(firstNonEmpty(s.getenv("ZHIPU_API_KEY"), s.getenv("BIGMODEL_API_KEY"), s.getenv("GLM_API_KEY"))); key != "" {
		return "open.bigmodel.cn", key, true
	}
	return "", "", false
}

func (s quotaSource) zcodeV2Login(dir string) (host, key string, configured bool, err error) {
	path := filepath.Join(dir, "v2", "provider_config.json")
	if s.getenv("ZCODE_PERSONAL_PROVIDER_CONFIG_FILE") != "" {
		path = s.dir("ZCODE_PERSONAL_PROVIDER_CONFIG_FILE")
	}
	var config struct {
		Schema int `json:"schemaVersion"`
		Config struct {
			Model struct {
				Provider string `json:"providerId"`
			} `json:"defaultModelSelection"`
		} `json:"config"`
	}
	saved, ok := quotaJSON[json.RawMessage](path)
	if !ok || json.Unmarshal(saved, &config) != nil || config.Schema < 0 || config.Schema > 1 || config.Config.Model.Provider == "" {
		return "", "", false, nil
	}
	id := config.Config.Model.Provider
	switch id {
	case zcodeGlobalPlan:
		host = "api.z.ai"
	case zcodeChinaPlan:
		host = "open.bigmodel.cn"
	default:
		// A legacy login may belong to a different provider than the selected account.
		return "", "", true, ErrQuotaNoPlan
	}
	credentials, _ := quotaJSON[map[string]string](filepath.Join(dir, "v2", "credentials.json"))
	secrets := s.zcodeCredentialSecrets(dir)
	identity, err := openZCodeCredential(credentials["account-provider:"+id+":identity"], secrets)
	if err != nil {
		return host, "", true, err
	}
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return host, "", true, nil
	}
	escaped := strings.NewReplacer("+", "%20", "%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*").Replace(url.QueryEscape(identity))
	value := credentials["account-provider:coding-plan:"+id+":account:"+escaped+":api-key"]
	apiKey, err := openZCodeCredential(value, secrets)
	if err != nil {
		return host, "", true, err
	}
	return host, strings.TrimSpace(apiKey), true, nil
}

func (s quotaSource) zcodeCredentialSecrets(dir string) zcodeSecrets {
	rawEnvSecret := s.getenv("ZCODE_CREDENTIAL_SECRET")
	secretFileEnv := strings.TrimSpace(s.getenv("ZCODE_CREDENTIAL_SECRET_FILE"))
	v1 := strings.TrimSpace(rawEnvSecret)
	if v1 == "" {
		name := "unknown"
		if current, err := user.Current(); err == nil {
			name = current.Username
		}
		platform := runtime.GOOS
		if platform == "windows" {
			platform = "win32"
			if i := strings.LastIndexByte(name, '\\'); i >= 0 {
				name = name[i+1:]
			}
		}
		v1 = "zcode-credential-fallback:" + platform + ":" + s.home + ":" + name
	}
	var v2Env string
	switch {
	case rawEnvSecret != "" && secretFileEnv != "":
		// Reject conflicting env secret and secret-file configuration rather than guessing.
	case rawEnvSecret != "":
		// Keep exact raw UTF-8 bytes so SHA-256 fingerprint matches ZCode even with whitespace.
		v2Env = rawEnvSecret
	case secretFileEnv != "":
		v2Env, _ = readZCodeSecretFile(s.dir("ZCODE_CREDENTIAL_SECRET_FILE"), false)
	case dir != "":
		// Default credential-secret file must be a private regular file on non-Windows.
		v2Env, _ = readZCodeSecretFile(filepath.Join(dir, "v2", "credential-secret"), true)
	}
	return zcodeSecrets{v1: v1, v2Env: v2Env}
}

func readZCodeSecretFile(path string, checkPerms bool) (string, bool) {
	if path == "" {
		return "", false
	}
	var (
		info os.FileInfo
		err  error
	)
	if checkPerms {
		info, err = os.Lstat(path)
	} else {
		info, err = os.Stat(path)
	}
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	if checkPerms && runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return "", false
	}
	if info.Size() < minZCodeSecretBytes || info.Size() > maxZCodeSecretBytes {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxZCodeSecretBytes+1))
	if err != nil || len(raw) < minZCodeSecretBytes || len(raw) > maxZCodeSecretBytes {
		return "", false
	}
	// Preserve exact raw bytes (including any trailing newline) to match ZCode's SHA-256 key derivation.
	return string(raw), true
}

func openZCodeCredential(value string, secrets zcodeSecrets) (string, error) {
	if !strings.HasPrefix(value, "enc:") {
		return value, nil
	}
	if encoded, ok := strings.CutPrefix(value, "enc:v1:"); ok {
		key := sha256.Sum256([]byte(secrets.v1))
		plain, ok := decryptZCodeAESGCM(encoded, key[:])
		if !ok {
			return "", errQuotaRead
		}
		return plain, nil
	}
	if rest, ok := strings.CutPrefix(value, "enc:v2:"); ok {
		// ZCode v4 envelope: enc:v2:<mode>:<fingerprint24hex>:<nonce.tag.ciphertext>.
		parts := strings.Split(rest, ":")
		if len(parts) != 3 {
			return "", errQuotaRead
		}
		mode, fingerprint, payload := parts[0], parts[1], parts[2]
		fields := strings.Split(payload, ".")
		if !isHex24(fingerprint) || len(fields) != 3 || fields[0] == "" || fields[1] == "" || fields[2] == "" {
			return "", errQuotaRead
		}
		switch mode {
		case "os":
			// OS-keychain-backed credentials cannot be decrypted by external processes.
			return "", ErrQuotaOSKeychain
		case "env":
			if secrets.v2Env == "" {
				return "", errQuotaRead
			}
			key := sha256.Sum256([]byte(secrets.v2Env))
			// Fingerprint is the first 24 hex chars of sha256(key) to reject mismatched secrets early.
			fpSum := sha256.Sum256(key[:])
			wantFP := hex.EncodeToString(fpSum[:12])
			if subtle.ConstantTimeCompare([]byte(strings.ToLower(fingerprint)), []byte(wantFP)) != 1 {
				return "", errQuotaRead
			}
			plain, ok := decryptZCodeAESGCM(payload, key[:])
			if !ok {
				return "", errQuotaRead
			}
			return plain, nil
		default:
			return "", errQuotaRead
		}
	}
	return "", errQuotaRead
}

func decryptZCodeAESGCM(encoded string, key []byte) (string, bool) {
	fields := strings.Split(encoded, ".")
	if len(fields) != 3 {
		return "", false
	}
	nonce, nonceErr := base64.RawURLEncoding.DecodeString(fields[0])
	tag, tagErr := base64.RawURLEncoding.DecodeString(fields[1])
	data, dataErr := base64.RawURLEncoding.DecodeString(fields[2])
	if nonceErr != nil || tagErr != nil || dataErr != nil || len(nonce) != 12 || len(tag) != 16 {
		return "", false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", false
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", false
	}
	// ZCode stores the authentication tag before the ciphertext (nonce.tag.ciphertext).
	// Go's cipher.AEAD.Open expects ciphertext followed by the tag.
	sealed := make([]byte, 0, len(data)+len(tag))
	sealed = append(sealed, data...)
	sealed = append(sealed, tag...)
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return "", false
	}
	return string(plain), true
}

func isHex24(s string) bool {
	if len(s) != 24 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func zcodeHeaders(key string) map[string]string {
	return map[string]string{
		"Authorization":   key,
		"Accept-Language": "en-US,en",
		"Content-Type":    "application/json",
	}
}

func (s quotaSource) zcodeWeb(ctx context.Context, host, key string) (Quota, error) {
	key = strings.TrimSpace(key)
	if host == "" || strings.HasPrefix(key, "!") {
		return Quota{}, ErrQuotaUnavailable
	}
	headers := zcodeHeaders(key)
	q, err := s.fetch(ctx, "https://"+host+zcodeUsagePath, key, headers, parseZCodeQuota)
	if !errors.Is(err, ErrQuotaNoPlan) {
		return q, err
	}
	// When the personal endpoint returns code 500 + "no coding plan", probe Team Coding
	// Plan projects via getCustomerInfo and query type=2 with organization/project headers.
	infoData, infoErr := s.fetchBytes(ctx, "https://"+host+zcodeCustomerInfoPath, key, headers)
	if infoErr != nil {
		var limited *QuotaRateLimit
		if errors.As(infoErr, &limited) {
			return Quota{}, limited
		}
		if errors.Is(infoErr, errQuotaAuth) {
			return Quota{}, errQuotaAuth
		}
		return Quota{}, ErrQuotaNoPlan
	}
	targets := parseZCodeTeamProjects(infoData)
	if len(targets) == 0 {
		return Quota{}, ErrQuotaNoPlan
	}
	var lastErr error = ErrQuotaNoPlan
	for _, target := range targets {
		teamHeaders := zcodeHeaders(key)
		teamHeaders["bigmodel-organization"] = target.organizationID
		teamHeaders["bigmodel-project"] = target.projectID
		tq, terr := s.fetch(ctx, "https://"+host+zcodeUsagePath+"?type=2", key, teamHeaders, parseZCodeQuota)
		if terr == nil {
			return tq, nil
		}
		var limited *QuotaRateLimit
		if errors.As(terr, &limited) {
			return Quota{}, limited
		}
		if !errors.Is(terr, ErrQuotaNoPlan) && !errors.Is(terr, ErrQuotaUnavailable) {
			lastErr = terr
		}
	}
	return Quota{}, lastErr
}

func parseZCodeTeamProjects(data []byte) []zcodeTeamTarget {
	var reply struct {
		Success *bool `json:"success"`
		Code    int   `json:"code"`
		Data    struct {
			Organizations []struct {
				OrganizationID json.RawMessage `json:"organizationId"`
				Projects       []struct {
					ProjectID   json.RawMessage `json:"projectId"`
					ProjectType json.RawMessage `json:"projectType"`
				} `json:"projects"`
			} `json:"organizations"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &reply) != nil {
		return nil
	}
	if (reply.Success != nil && !*reply.Success) || (reply.Code != 0 && reply.Code != 200) {
		return nil
	}
	seen := make(map[zcodeTeamTarget]bool)
	var targets []zcodeTeamTarget
	for _, org := range reply.Data.Organizations {
		orgID := zcodeHeaderID(org.OrganizationID)
		if !isPrintableASCII(orgID) {
			continue
		}
		for _, proj := range org.Projects {
			if !isZCodeTeamProjectType(proj.ProjectType) {
				continue
			}
			projID := zcodeHeaderID(proj.ProjectID)
			if !isPrintableASCII(projID) {
				continue
			}
			target := zcodeTeamTarget{organizationID: orgID, projectID: projID}
			if seen[target] {
				continue
			}
			seen[target] = true
			targets = append(targets, target)
			if len(targets) >= maxZCodeTeamTargets {
				return targets
			}
		}
	}
	return targets
}

func zcodeHeaderID(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&n) == nil {
		return strings.TrimSpace(n.String())
	}
	return ""
}

func isZCodeTeamProjectType(raw json.RawMessage) bool {
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n == 2
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s) == "2"
	}
	return false
}

func isPrintableASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}
