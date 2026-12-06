package jasna

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
)

// Standard rclone password obscure AES-256-CTR key (from rclone fs/config/obscure).
var rcloneObscureKey = []byte{
	0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d,
	0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
	0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb,
	0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38,
}

var (
	reSafeRemoteSectionName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	reSafeRemoteType        = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
)

// ObscureRclonePassword encrypts a plaintext password using rclone's standard obscure format.
func ObscureRclonePassword(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	block, err := aes.NewCipher(rcloneObscureKey)
	if err != nil {
		return "", err
	}
	ciphertext := make([]byte, aes.BlockSize+len(plain))
	iv := ciphertext[:aes.BlockSize]
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return "", fmt.Errorf("生成随机 IV 失败: %w", err)
	}
	stream := cipher.NewCTR(block, iv)
	stream.XORKeyStream(ciphertext[aes.BlockSize:], []byte(plain))
	return base64.RawURLEncoding.EncodeToString(ciphertext), nil
}

// RevealRclonePassword decrypts an rclone obscured password back to plaintext.
func RevealRclonePassword(obscured string) (string, error) {
	ciphertext, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(obscured))
	if err != nil {
		return "", err
	}
	if len(ciphertext) < aes.BlockSize {
		return "", errors.New("obscured password too short")
	}
	block, err := aes.NewCipher(rcloneObscureKey)
	if err != nil {
		return "", err
	}
	iv := ciphertext[:aes.BlockSize]
	buf := make([]byte, len(ciphertext)-aes.BlockSize)
	stream := cipher.NewCTR(block, iv)
	stream.XORKeyStream(buf, ciphertext[aes.BlockSize:])
	return string(buf), nil
}

// ExtractOAuthTokenJSON extracts the JSON object from raw `rclone authorize` paste output.
func ExtractOAuthTokenJSON(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if start := strings.IndexByte(s, '{'); start >= 0 {
		if end := strings.LastIndexByte(s, '}'); end > start {
			return strings.TrimSpace(s[start : end+1])
		}
	}
	return s
}

func rcloneProviderDisplayLabel(remoteType, provider string) string {
	rt := strings.ToLower(strings.TrimSpace(remoteType))
	pv := strings.ToLower(strings.TrimSpace(provider))
	switch rt {
	case "drive":
		return "Google Drive"
	case "onedrive":
		return "OneDrive"
	case "dropbox":
		return "Dropbox"
	case "s3":
		switch pv {
		case "cloudflare":
			return "Cloudflare R2"
		case "alibaba":
			return "阿里云 OSS"
		case "tencentcos":
			return "腾讯云 COS"
		case "aws":
			return "AWS S3"
		case "minio":
			return "MinIO"
		case "backblaze":
			return "Backblaze S3"
		default:
			return "S3 对象存储"
		}
	case "webdav":
		switch pv {
		case "nextcloud":
			return "Nextcloud (WebDAV)"
		case "owncloud":
			return "ownCloud (WebDAV)"
		case "sharepoint", "sharepoint-ntlm":
			return "SharePoint (WebDAV)"
		default:
			return "WebDAV"
		}
	case "b2":
		return "Backblaze B2"
	case "sftp":
		return "SFTP"
	case "ftp":
		return "FTP"
	case "smb":
		return "SMB / NAS"
	case "mega":
		return "MEGA"
	case "pikpak":
		return "PikPak"
	case "box":
		return "Box"
	case "pcloud":
		return "pCloud"
	case "yandex":
		return "Yandex Disk"
	case "crypt":
		return "rclone Crypt"
	case "alias":
		return "rclone Alias"
	default:
		if rt == "" {
			return "rclone 云盘"
		}
		return strings.ToUpper(rt[:1]) + rt[1:]
	}
}

// ParseRcloneRemoteDetailsFromINI parses [section] blocks and extracts type/provider/display label.
func ParseRcloneRemoteDetailsFromINI(raw string) []RcloneRemoteDetail {
	var out []RcloneRemoteDetail
	idxByName := make(map[string]int)
	curIdx := -1
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
			continue
		}
		if len(s) >= 3 && s[0] == '[' && s[len(s)-1] == ']' {
			name := strings.TrimSpace(s[1 : len(s)-1])
			if name == "" || strings.ContainsAny(name, " \t:/\\[]") {
				curIdx = -1
				continue
			}
			fullName := name + ":"
			if existing, ok := idxByName[fullName]; ok {
				curIdx = existing
				continue
			}
			idxByName[fullName] = len(out)
			curIdx = len(out)
			out = append(out, RcloneRemoteDetail{
				Name:   fullName,
				Label:  "rclone 云盘",
				Fields: make(map[string]string),
			})
			continue
		}
		if curIdx < 0 {
			continue
		}
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(s[:eq]))
		v := strings.TrimSpace(s[eq+1:])
		if out[curIdx].Fields == nil {
			out[curIdx].Fields = make(map[string]string)
		}
		if k != "" && k != "type" {
			out[curIdx].Fields[k] = v
		}
		switch k {
		case "type":
			out[curIdx].Type = strings.ToLower(v)
		case "provider", "vendor":
			if out[curIdx].Provider == "" || k == "provider" {
				out[curIdx].Provider = v
			}
		}
	}
	for i := range out {
		out[i].Label = rcloneProviderDisplayLabel(out[i].Type, out[i].Provider)
	}
	return out
}

func sanitizeINIValue(raw, label string) (string, error) {
	v := strings.TrimSpace(raw)
	if strings.ContainsAny(v, "\r\n\x00") {
		return "", fmt.Errorf("%s 不能包含换行符或空字符", label)
	}
	return v, nil
}

// BuildRcloneRemoteSection validates fields and produces normalized rclone.conf key=value pairs.
func BuildRcloneRemoteSection(req UpsertRcloneRemoteRequest) (string, [][2]string, error) {
	secName := strings.TrimSuffix(strings.TrimSpace(req.Name), ":")
	if !reSafeRemoteSectionName.MatchString(secName) {
		return "", nil, errors.New("远端名称仅支持 1-64 位字母、数字、下划线或连字符（如 onedrive、r2、alist）")
	}
	rtype := strings.ToLower(strings.TrimSpace(req.Type))
	if !reSafeRemoteType.MatchString(rtype) {
		return "", nil, errors.New("请指定有效的 rclone 云盘类型 (type)")
	}

	fields := make(map[string]string, len(req.Fields))
	for k, v := range req.Fields {
		cleanKey := strings.TrimSpace(k)
		if cleanKey == "" || strings.ContainsAny(cleanKey, "=\r\n\x00[]") {
			continue
		}
		cleanVal, err := sanitizeINIValue(v, cleanKey)
		if err != nil {
			return "", nil, err
		}
		if cleanVal != "" {
			fields[cleanKey] = cleanVal
		}
	}

	emitted := map[string]bool{
		"type":              true,
		"_pass_is_obscured": true,
	}
	pairs := [][2]string{{"type", rtype}}
	appendKV := func(k, v string) {
		emitted[k] = true
		if v != "" {
			pairs = append(pairs, [2]string{k, v})
		}
	}
	obscureIfNeeded := func(raw string) (string, error) {
		if raw == "" {
			return "", nil
		}
		if fields["_pass_is_obscured"] == "true" {
			return raw, nil
		}
		return ObscureRclonePassword(raw)
	}

	switch rtype {
	case "drive":
		tok := ExtractOAuthTokenJSON(fields["token"])
		if tok == "" {
			return "", nil, errors.New("Google Drive 需要提供 OAuth token JSON（可执行 rclone authorize \"drive\" 获取）")
		}
		scope := fields["scope"]
		if scope == "" {
			scope = "drive"
		}
		appendKV("scope", scope)
		appendKV("client_id", fields["client_id"])
		appendKV("client_secret", fields["client_secret"])
		appendKV("root_folder_id", fields["root_folder_id"])
		appendKV("team_drive", fields["team_drive"])
		appendKV("token", tok)

	case "onedrive":
		tok := ExtractOAuthTokenJSON(fields["token"])
		if tok == "" {
			return "", nil, errors.New("OneDrive 需要提供 OAuth token JSON（可执行 rclone authorize \"onedrive\" 获取）")
		}
		dt := fields["drive_type"]
		if dt == "" {
			dt = "personal"
		}
		appendKV("drive_type", dt)
		appendKV("drive_id", fields["drive_id"])
		appendKV("region", fields["region"])
		appendKV("client_id", fields["client_id"])
		appendKV("client_secret", fields["client_secret"])
		appendKV("token", tok)

	case "dropbox", "box", "pcloud", "yandex":
		tok := ExtractOAuthTokenJSON(fields["token"])
		if tok == "" {
			return "", nil, fmt.Errorf("%s 需要提供 OAuth token JSON（可执行 rclone authorize \"%s\" 获取）", rcloneProviderDisplayLabel(rtype, ""), rtype)
		}
		if rtype == "pcloud" {
			appendKV("hostname", fields["hostname"])
		}
		appendKV("client_id", fields["client_id"])
		appendKV("client_secret", fields["client_secret"])
		appendKV("token", tok)

	case "s3":
		provider := strings.TrimSpace(req.Provider)
		if provider == "" {
			provider = fields["provider"]
		}
		if provider == "" {
			provider = "Other"
		}
		ak := fields["access_key_id"]
		sk := fields["secret_access_key"]
		if ak == "" || sk == "" {
			return "", nil, errors.New("S3 / R2 / OSS 需要填写 Access Key ID 与 Secret Access Key")
		}
		appendKV("provider", provider)
		appendKV("access_key_id", ak)
		appendKV("secret_access_key", sk)
		appendKV("endpoint", fields["endpoint"])
		appendKV("region", fields["region"])
		acl := fields["acl"]
		if acl == "" && strings.EqualFold(provider, "Cloudflare") {
			acl = "private"
		}
		appendKV("acl", acl)
		appendKV("force_path_style", fields["force_path_style"])
		if strings.EqualFold(provider, "Cloudflare") && fields["no_check_bucket"] == "" {
			appendKV("no_check_bucket", "true")
		} else {
			appendKV("no_check_bucket", fields["no_check_bucket"])
		}

	case "webdav":
		rawURL := fields["url"]
		if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
			return "", nil, errors.New("WebDAV URL 必须以 http:// 或 https:// 开头")
		}
		vendor := fields["vendor"]
		if vendor == "" {
			vendor = strings.TrimSpace(req.Provider)
		}
		if vendor == "" {
			vendor = "other"
		}
		appendKV("url", rawURL)
		appendKV("vendor", vendor)
		appendKV("user", fields["user"])
		if fields["pass"] != "" {
			obs, err := obscureIfNeeded(fields["pass"])
			if err != nil {
				return "", nil, err
			}
			appendKV("pass", obs)
		}
		appendKV("bearer_token", fields["bearer_token"])

	case "b2":
		if fields["account"] == "" || fields["key"] == "" {
			return "", nil, errors.New("Backblaze B2 需要填写 Account ID 与 Application Key")
		}
		appendKV("account", fields["account"])
		appendKV("key", fields["key"])

	case "sftp":
		if fields["host"] == "" || fields["user"] == "" {
			return "", nil, errors.New("SFTP 需要填写主机地址与用户名")
		}
		appendKV("host", fields["host"])
		appendKV("user", fields["user"])
		port := fields["port"]
		if port == "" {
			port = "22"
		}
		appendKV("port", port)
		if fields["pass"] != "" {
			obs, err := obscureIfNeeded(fields["pass"])
			if err != nil {
				return "", nil, err
			}
			appendKV("pass", obs)
		}
		appendKV("key_file", fields["key_file"])

	case "ftp":
		if fields["host"] == "" || fields["user"] == "" {
			return "", nil, errors.New("FTP 需要填写主机地址与用户名")
		}
		appendKV("host", fields["host"])
		appendKV("user", fields["user"])
		port := fields["port"]
		if port == "" {
			port = "21"
		}
		appendKV("port", port)
		if fields["pass"] != "" {
			obs, err := obscureIfNeeded(fields["pass"])
			if err != nil {
				return "", nil, err
			}
			appendKV("pass", obs)
		}
		appendKV("explicit_tls", fields["explicit_tls"])

	case "smb":
		if fields["host"] == "" || fields["user"] == "" {
			return "", nil, errors.New("SMB / NAS 需要填写主机地址与用户名")
		}
		appendKV("host", fields["host"])
		appendKV("user", fields["user"])
		appendKV("port", fields["port"])
		appendKV("domain", fields["domain"])
		if fields["pass"] != "" {
			obs, err := obscureIfNeeded(fields["pass"])
			if err != nil {
				return "", nil, err
			}
			appendKV("pass", obs)
		}

	case "mega", "pikpak":
		if fields["user"] == "" || fields["pass"] == "" {
			return "", nil, fmt.Errorf("%s 需要填写账号与密码", rcloneProviderDisplayLabel(rtype, ""))
		}
		appendKV("user", fields["user"])
		obs, err := obscureIfNeeded(fields["pass"])
		if err != nil {
			return "", nil, err
		}
		appendKV("pass", obs)

	default:
		if strings.TrimSpace(req.Provider) != "" && fields["provider"] == "" {
			appendKV("provider", strings.TrimSpace(req.Provider))
		}
	}

	// Preserve and emit any additional/custom rclone key=value options not handled above.
	var extraKeys []string
	for k := range fields {
		if emitted[k] {
			continue
		}
		extraKeys = append(extraKeys, k)
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		val := fields[k]
		if k == "pass" {
			obs, err := obscureIfNeeded(val)
			if err != nil {
				return "", nil, err
			}
			val = obs
		}
		appendKV(k, val)
	}

	return secName, pairs, nil
}

// UpsertRcloneINISection replaces an existing [sectionName] block or appends it cleanly.
func UpsertRcloneINISection(existingINI, sectionName string, kvPairs [][2]string) string {
	var blockLines []string
	blockLines = append(blockLines, "["+sectionName+"]")
	for _, kv := range kvPairs {
		blockLines = append(blockLines, kv[0]+" = "+kv[1])
	}
	newBlock := strings.Join(blockLines, "\n")

	normalized := strings.ReplaceAll(strings.TrimSpace(existingINI), "\r\n", "\n")
	if normalized == "" {
		return newBlock + "\n"
	}

	lines := strings.Split(normalized, "\n")
	var out []string
	inTarget := false
	replaced := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) >= 3 && trimmed[0] == '[' && trimmed[len(trimmed)-1] == ']' {
			hdr := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			if hdr == sectionName {
				if !replaced {
					if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
						out = append(out, "")
					}
					out = append(out, blockLines...)
					replaced = true
				}
				inTarget = true
				continue
			}
			inTarget = false
		}
		if inTarget {
			continue
		}
		out = append(out, line)
	}

	if !replaced {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, blockLines...)
	}

	res := strings.TrimSpace(strings.Join(out, "\n"))
	if res == "" {
		return ""
	}
	return res + "\n"
}

// RemoveRcloneINISection removes [sectionName] and its keys from an INI string.
func RemoveRcloneINISection(existingINI, sectionName string) string {
	target := strings.TrimSuffix(strings.TrimSpace(sectionName), ":")
	normalized := strings.ReplaceAll(strings.TrimSpace(existingINI), "\r\n", "\n")
	if normalized == "" || target == "" {
		return ""
	}

	lines := strings.Split(normalized, "\n")
	var out []string
	skipping := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) >= 3 && trimmed[0] == '[' && trimmed[len(trimmed)-1] == ']' {
			hdr := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			if hdr == target {
				skipping = true
				continue
			}
			skipping = false
		}
		if skipping {
			continue
		}
		out = append(out, line)
	}
	res := strings.TrimSpace(strings.Join(out, "\n"))
	if res == "" {
		return ""
	}
	return res + "\n"
}
