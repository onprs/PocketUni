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
	"strings"
	"time"
)

// 平台 X-Sign 使用的默认 AES-128 密钥。
var defaultSignKey = []byte{121, 121, 0, 19, 5, 49, 2, 43, 13, 17, 11, 9, 4, 29, 60, 11}

// SignAlphabet 是 X-Sign 随机串 echo 使用的 62 字符表。
const SignAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// DefaultSignKey 返回默认 X-Sign 密钥的副本。
func DefaultSignKey() []byte {
	out := make([]byte, len(defaultSignKey))
	copy(out, defaultSignKey)
	return out
}

// SignPayload 表示 X-Sign 明文载荷结构。
type SignPayload struct {
	Echo      string `json:"echo"`
	Timestamp string `json:"timestamp"`
	Client    string `json:"client"`
}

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
		Key:    DefaultSignKey(),
		Client: "web",
		Now:    time.Now,
		Rand:   rand.Reader,
	}
}

// Sign 返回 base64(iv || AES-CBC-PKCS7(JSON(echo,timestamp,client)))。
func (s *Signer) Sign() (string, error) {
	if s == nil {
		return "", errors.New("pocketuni: 签名器为空")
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
	iv := make([]byte, aes.BlockSize)
	if _, err := io.ReadFull(reader, iv); err != nil {
		return "", fmt.Errorf("pocketuni: 生成签名 IV 失败: %w", err)
	}
	return s.SignWithParams(echo, now().Unix(), iv)
}

// SignWithParams 使用显式指定的 echo、秒级时间戳与 16 字节 IV 生成确定性 X-Sign，便于跨语言测试向量验证。
func (s *Signer) SignWithParams(echo string, timestamp int64, iv []byte) (string, error) {
	if s == nil {
		return "", errors.New("pocketuni: 签名器为空")
	}
	if len(iv) != aes.BlockSize {
		return "", fmt.Errorf("pocketuni: IV 长度必须为 %d 字节，当前为 %d", aes.BlockSize, len(iv))
	}
	key := s.Key
	if len(key) == 0 {
		key = defaultSignKey
	}
	client := s.Client
	if client == "" {
		client = "web"
	}

	plaintext, err := json.Marshal(SignPayload{
		Echo:      echo,
		Timestamp: strconv.FormatInt(timestamp, 10),
		Client:    client,
	})
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("pocketuni: 初始化签名密钥失败: %w", err)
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

// DecryptSign 解密并校验 X-Sign 格式，返回明文载荷。key 为空时使用默认密钥。
func DecryptSign(sign string, key []byte) (*SignPayload, error) {
	if sign == "" {
		return nil, errors.New("pocketuni: 缺少 X-Sign")
	}
	if len(key) == 0 {
		key = defaultSignKey
	}
	raw, err := base64.StdEncoding.DecodeString(sign)
	if err != nil {
		return nil, fmt.Errorf("pocketuni: X-Sign 不是有效 Base64: %w", err)
	}
	if len(raw) < aes.BlockSize*2 || (len(raw)-aes.BlockSize)%aes.BlockSize != 0 {
		return nil, errors.New("pocketuni: X-Sign 长度无效")
	}
	iv := raw[:aes.BlockSize]
	ciphertext := raw[aes.BlockSize:]
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("pocketuni: 初始化签名密钥失败: %w", err)
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ciphertext)

	padLen := int(plain[len(plain)-1])
	if padLen <= 0 || padLen > aes.BlockSize || padLen > len(plain) {
		return nil, errors.New("pocketuni: X-Sign PKCS7 填充无效")
	}
	for _, b := range plain[len(plain)-padLen:] {
		if int(b) != padLen {
			return nil, errors.New("pocketuni: X-Sign PKCS7 填充无效")
		}
	}
	plain = plain[:len(plain)-padLen]

	var payload SignPayload
	if err := json.Unmarshal(plain, &payload); err != nil {
		return nil, fmt.Errorf("pocketuni: X-Sign 明文 JSON 无效: %w", err)
	}
	if len(payload.Echo) != 16 {
		return nil, fmt.Errorf("pocketuni: echo 长度错误: %d", len(payload.Echo))
	}
	for _, r := range payload.Echo {
		if !strings.ContainsRune(SignAlphabet, r) {
			return nil, errors.New("pocketuni: echo 包含非法字符")
		}
	}
	if _, err := strconv.ParseInt(payload.Timestamp, 10, 64); err != nil {
		return nil, fmt.Errorf("pocketuni: timestamp 无效: %w", err)
	}
	if strings.TrimSpace(payload.Client) == "" {
		return nil, errors.New("pocketuni: client 不能为空")
	}
	return &payload, nil
}

func randomEcho(reader io.Reader, n int) (string, error) {
	out := make([]byte, 0, n)
	buf := make([]byte, n*2)
	for len(out) < n {
		if _, err := io.ReadFull(reader, buf); err != nil {
			return "", fmt.Errorf("pocketuni: 生成随机串失败: %w", err)
		}
		for _, b := range buf {
			// 拒绝采样，避免取模偏差（62 * 4 = 248）。
			if b >= 248 {
				continue
			}
			out = append(out, SignAlphabet[int(b)%len(SignAlphabet)])
			if len(out) == n {
				break
			}
		}
	}
	return string(out), nil
}
