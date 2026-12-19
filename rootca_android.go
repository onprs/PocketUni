//go:build android

package pocketuni

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
)

// Android 14+ 将可更新系统根证书迁至 Conscrypt APEX 目录；
// 在标准 SystemCertPool 之外补充扫描该目录，避免原生 Go TLS 握手出现未知 CA 错误。
var androidExtraCertDirs = []string{
	"/apex/com.android.conscrypt/cacerts",
	"/system/etc/security/cacerts",
	"/data/misc/keychain/certs-added",
}

// BuildTLSConfig 构建包含 Android 系统及可选附加 PEM 根证书的 TLS 配置。
func BuildTLSConfig(extraPEMs []string) (*tls.Config, error) {
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	for _, dir := range androidExtraCertDirs {
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			data, fileErr := os.ReadFile(filepath.Join(dir, entry.Name()))
			if fileErr != nil || len(data) == 0 {
				continue
			}
			if !pool.AppendCertsFromPEM(data) {
				if cert, parseErr := x509.ParseCertificate(data); parseErr == nil {
					pool.AddCert(cert)
				}
			}
		}
	}
	for _, pemData := range extraPEMs {
		if pemData == "" {
			continue
		}
		if !pool.AppendCertsFromPEM([]byte(pemData)) {
			return nil, errors.New("pocketuni: 附加根证书 PEM 格式无效")
		}
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    pool,
	}, nil
}
