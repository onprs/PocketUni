package pocketuni

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
)

// 官网 X-Sign 使用的 AES-128 密钥。
var defaultSignKey = []byte{121, 121, 0, 19, 5, 49, 2, 43, 13, 17, 11, 9, 4, 29, 60, 11}

const signAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// Signer 生成报名接口所需的 X-Sign 请求头。
type Signer struct {
	Key    []byte
	Client string
	Now    func() time.Time
	Rand   io.Reader
}

// NewSigner 返回默认签名器。
func NewSigner() *Signer {
	return &Signer{
		Key:    defaultSignKey,
		Client: "web",
		Now:    time.Now,
		Rand:   rand.Reader,
	}
}

type signPayload struct {
	Echo      string `json:"echo"`
	Timestamp string `json:"timestamp"`
	Client    string `json:"client"`
}

// Sign 返回 base64(iv || AES-CBC(JSON(echo,timestamp,client))).
func (s *Signer) Sign() (string, error) {
	if s == nil {
		return "", errors.New("pocketuni: 签名器为空")
	}
	key := s.Key
	if len(key) == 0 {
		key = defaultSignKey
	}
	client := s.Client
	if client == "" {
		client = "web"
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	reader := s.Rand
	if reader == nil {
		reader = rand.Reader
	}

	echo, err := randomEcho(reader, 16)
	if err != nil {
		return "", err
	}
	plaintext, err := json.Marshal(signPayload{
		Echo:      echo,
		Timestamp: strconv.FormatInt(now().Unix(), 10),
		Client:    client,
	})
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("pocketuni: 初始化签名密钥失败: %w", err)
	}
	iv := make([]byte, aes.BlockSize)
	if _, err := io.ReadFull(reader, iv); err != nil {
		return "", fmt.Errorf("pocketuni: 生成签名 IV 失败: %w", err)
	}
	padLen := aes.BlockSize - len(plaintext)%aes.BlockSize
	buf := make([]byte, len(iv)+len(plaintext)+padLen)
	copy(buf, iv)
	copy(buf[len(iv):], plaintext)
	for i := len(iv) + len(plaintext); i < len(buf); i++ {
		buf[i] = byte(padLen)
	}
	mode := cipher.NewCBCEncrypter(block, iv)
	mode.CryptBlocks(buf[aes.BlockSize:], buf[aes.BlockSize:])
	return base64.StdEncoding.EncodeToString(buf), nil
}

func randomEcho(reader io.Reader, n int) (string, error) {
	out := make([]byte, 0, n)
	buf := make([]byte, n*2)
	for len(out) < n {
		if _, err := io.ReadFull(reader, buf); err != nil {
			return "", fmt.Errorf("pocketuni: 生成随机串失败: %w", err)
		}
		for _, b := range buf {
			// 拒绝采样，避免取模偏差。
			if b >= 248 {
				continue
			}
			out = append(out, signAlphabet[int(b)%len(signAlphabet)])
			if len(out) == n {
				break
			}
		}
	}
	return string(out), nil
}
