// Package envcfg 提供命令行工具与本地验证使用的 .env 及环境变量凭据加载能力。
package envcfg

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Credentials 表示本地运行凭据。
type Credentials struct {
	School   string
	SchoolID int64
	Username string
	Password string
	Device   string
}

// Load 从 .env 文件读取凭据，并用 POCKETUNI_* 环境变量覆盖。
func Load(path string) (Credentials, error) {
	if path == "" {
		path = os.Getenv("POCKETUNI_ENV")
	}
	if path == "" {
		path = ".env"
	}

	values := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return Credentials{}, fmt.Errorf("pocketuni: 读取 %s 失败: %w", path, err)
		}
	} else {
		defer f.Close()
		parsed, parseErr := parseDotEnv(f)
		if parseErr != nil {
			return Credentials{}, fmt.Errorf("pocketuni: 解析 %s 失败: %w", path, parseErr)
		}
		values = parsed
	}

	var creds Credentials
	creds.School = firstValue(values, "school", "schoolname", "schoolName")
	creds.Username = firstValue(values, "username", "userName")
	creds.Password = firstValue(values, "password")
	creds.Device = firstValue(values, "device")
	sidRaw := firstValue(values, "schoolId", "schoolid", "sid")
	if sidRaw != "" {
		sid, parseErr := strconv.ParseInt(sidRaw, 10, 64)
		if parseErr != nil {
			return Credentials{}, fmt.Errorf("pocketuni: schoolId 无效: %w", parseErr)
		}
		creds.SchoolID = sid
	}

	if v := os.Getenv("POCKETUNI_SCHOOL"); v != "" {
		creds.School = v
	}
	if v := os.Getenv("POCKETUNI_USERNAME"); v != "" {
		creds.Username = v
	}
	if v := os.Getenv("POCKETUNI_PASSWORD"); v != "" {
		creds.Password = v
	}
	if v := os.Getenv("POCKETUNI_DEVICE"); v != "" {
		creds.Device = v
	}
	if v := os.Getenv("POCKETUNI_SCHOOL_ID"); v != "" {
		sid, parseErr := strconv.ParseInt(v, 10, 64)
		if parseErr != nil {
			return Credentials{}, fmt.Errorf("pocketuni: POCKETUNI_SCHOOL_ID 无效: %w", parseErr)
		}
		creds.SchoolID = sid
	}
	return creds, nil
}

func firstValue(values map[string]string, keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(values[key]); v != "" {
			return v
		}
	}
	return ""
}

func parseDotEnv(f *os.File) (map[string]string, error) {
	values := map[string]string{}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	first := true
	for scanner.Scan() {
		line := scanner.Text()
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			first = false
		}
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		} else if idx := strings.Index(val, " #"); idx >= 0 {
			val = strings.TrimSpace(val[:idx])
		}
		values[key] = val
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return values, nil
}
