//go:build !android

package pocketuni

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
)

// BuildTLSConfig 构建标准系统及可选附加 PEM 根证书的 TLS 配置。
func BuildTLSConfig(extraPEMs []string) (*tls.Config, error) {
	if len(extraPEMs) == 0 {
		return &tls.Config{MinVersion: tls.VersionTLS12}, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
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
