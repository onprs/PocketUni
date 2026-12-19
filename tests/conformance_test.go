package tests_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	pocketuni "github.com/onprs/PocketUni"
)

func loadVectorFile(t *testing.T, name string, out any) {
	t.Helper()
	path := filepath.Join("..", "spec", "v1", "vectors", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read vector %s: %v", path, err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("unmarshal vector %s: %v", path, err)
	}
}

func TestConformanceXSign(t *testing.T) {
	var vec struct {
		DefaultKeyHex   string `json:"defaultKeyHex"`
		DefaultKeyBytes []byte `json:"defaultKeyBytes"`
		Alphabet        string `json:"alphabet"`
		ValidCases      []struct {
			Name           string `json:"name"`
			KeyHex         string `json:"keyHex"`
			IVHex          string `json:"ivHex"`
			Echo           string `json:"echo"`
			Timestamp      string `json:"timestamp"`
			Client         string `json:"client"`
			ExpectedBase64 string `json:"expectedBase64"`
		} `json:"validCases"`
		InvalidDecodeCases []struct {
			Name   string `json:"name"`
			KeyHex string `json:"keyHex"`
			Base64 string `json:"base64"`
			Reason string `json:"reason"`
		} `json:"invalidDecodeCases"`
	}
	loadVectorFile(t, "x_sign.json", &vec)

	if hex.EncodeToString(pocketuni.DefaultSignKey()) != vec.DefaultKeyHex {
		t.Fatalf("default key hex mismatch")
	}
	if !reflect.DeepEqual(pocketuni.DefaultSignKey(), vec.DefaultKeyBytes) {
		t.Fatalf("default key bytes mismatch")
	}
	if pocketuni.SignAlphabet != vec.Alphabet {
		t.Fatalf("alphabet mismatch")
	}

	for _, tc := range vec.ValidCases {
		t.Run("encode-decode/"+tc.Name, func(t *testing.T) {
			key, _ := hex.DecodeString(tc.KeyHex)
			iv, _ := hex.DecodeString(tc.IVHex)
			ts, _ := strconv.ParseInt(tc.Timestamp, 10, 64)
			signer := &pocketuni.Signer{Key: key, Client: tc.Client}
			got, err := signer.SignWithParams(tc.Echo, ts, iv)
			if err != nil {
				t.Fatalf("SignWithParams failed: %v", err)
			}
			if got != tc.ExpectedBase64 {
				t.Fatalf("X-Sign mismatch:\n got: %s\nwant: %s", got, tc.ExpectedBase64)
			}
			payload, err := pocketuni.DecryptSign(got, key)
			if err != nil {
				t.Fatalf("DecryptSign failed: %v", err)
			}
			if payload.Echo != tc.Echo || payload.Timestamp != tc.Timestamp || payload.Client != tc.Client {
				t.Fatalf("decrypted payload mismatch: %+v", payload)
			}
		})
	}
	for _, tc := range vec.InvalidDecodeCases {
		t.Run("invalid/"+tc.Name, func(t *testing.T) {
			key, _ := hex.DecodeString(tc.KeyHex)
			if _, err := pocketuni.DecryptSign(tc.Base64, key); err == nil {
				t.Fatalf("expected error for invalid sign (%s)", tc.Reason)
			}
		})
	}
}

func TestConformanceEnvelope(t *testing.T) {
	var vec struct {
		Cases []struct {
			Name               string `json:"name"`
			HTTPStatus         int    `json:"httpStatus"`
			Body               string `json:"body"`
			ExpectSuccess      bool   `json:"expectSuccess"`
			ExpectCode         int    `json:"expectCode"`
			ExpectMessage      string `json:"expectMessage"`
			ExpectUnauthorized bool   `json:"expectUnauthorized"`
		} `json:"cases"`
	}
	loadVectorFile(t, "envelope.json", &vec)

	for _, tc := range vec.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.HTTPStatus)
				_, _ = w.Write([]byte(tc.Body))
			}))
			defer srv.Close()

			noRelogin := false
			client := pocketuni.NewClient(pocketuni.Config{
				BaseURL:     srv.URL,
				Token:       "tok",
				SID:         1,
				AutoRelogin: &noRelogin,
			})
			res, err := client.CancelJoin(context.Background(), 1)
			if tc.ExpectSuccess {
				if err != nil {
					t.Fatalf("expected success, got error: %v", err)
				}
				if tc.ExpectMessage != "" && res.Message != tc.ExpectMessage {
					t.Fatalf("message mismatch: got %q want %q", res.Message, tc.ExpectMessage)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error, got success")
			}
			if gotUnauth := pocketuni.IsUnauthorized(err); gotUnauth != tc.ExpectUnauthorized {
				t.Fatalf("unauthorized mismatch: got %v want %v", gotUnauth, tc.ExpectUnauthorized)
			}
			var gotCode int
			var gotMsg string
			if apiErr, ok := pocketuni.AsAPIError(err); ok {
				gotCode = apiErr.Code
				gotMsg = apiErr.Message
			} else if protoErr, ok := pocketuni.AsProtocolError(err); ok {
				gotCode = protoErr.Code
				gotMsg = protoErr.Message
			} else {
				t.Fatalf("unexpected error type: %T (%v)", err, err)
			}
			if tc.ExpectCode != 0 && gotCode != tc.ExpectCode {
				t.Fatalf("code mismatch: got %d want %d", gotCode, tc.ExpectCode)
			}
			if tc.ExpectMessage != "" && gotMsg != tc.ExpectMessage {
				t.Fatalf("message mismatch: got %q want %q", gotMsg, tc.ExpectMessage)
			}
		})
	}
}

func TestConformanceIntBool(t *testing.T) {
	var vec struct {
		ValidCases []struct {
			Name       string `json:"name"`
			RawJSON    string `json:"rawJson"`
			ExpectInt  int    `json:"expectInt"`
			ExpectBool bool   `json:"expectBool"`
		} `json:"validCases"`
		InvalidCases []struct {
			Name    string `json:"name"`
			RawJSON string `json:"rawJson"`
		} `json:"invalidCases"`
	}
	loadVectorFile(t, "int_bool.json", &vec)

	for _, tc := range vec.ValidCases {
		t.Run("valid/"+tc.Name, func(t *testing.T) {
			var v pocketuni.IntBool
			if err := json.Unmarshal([]byte(tc.RawJSON), &v); err != nil {
				t.Fatalf("Unmarshal failed: %v", err)
			}
			if v.Int() != tc.ExpectInt || v.Bool() != tc.ExpectBool {
				t.Fatalf("got int=%d bool=%v, want int=%d bool=%v", v.Int(), v.Bool(), tc.ExpectInt, tc.ExpectBool)
			}
		})
	}
	for _, tc := range vec.InvalidCases {
		t.Run("invalid/"+tc.Name, func(t *testing.T) {
			var v pocketuni.IntBool
			if err := json.Unmarshal([]byte(tc.RawJSON), &v); err == nil {
				t.Fatalf("expected error for %s, got %d", tc.RawJSON, v)
			}
		})
	}
}

func TestConformanceTimeParseAndOffset(t *testing.T) {
	var vec struct {
		ParseCases []struct {
			Name              string `json:"name"`
			Input             string `json:"input"`
			ExpectUnixSeconds int64  `json:"expectUnixSeconds"`
		} `json:"parseCases"`
		InvalidParseCases []struct {
			Name  string `json:"name"`
			Input string `json:"input"`
		} `json:"invalidParseCases"`
		OffsetCases []struct {
			Name                   string `json:"name"`
			RequestStartUnixMs     int64  `json:"requestStartUnixMs"`
			RequestEndUnixMs       int64  `json:"requestEndUnixMs"`
			ServerTimestampSeconds int64  `json:"serverTimestampSeconds"`
			ExpectOffsetMs         int64  `json:"expectOffsetMs"`
		} `json:"offsetCases"`
	}
	loadVectorFile(t, "time_parse.json", &vec)

	for _, tc := range vec.ParseCases {
		t.Run("parse/"+tc.Name, func(t *testing.T) {
			got, err := pocketuni.ParsePlatformTime(tc.Input, nil)
			if err != nil {
				t.Fatalf("ParsePlatformTime failed: %v", err)
			}
			if got.Unix() != tc.ExpectUnixSeconds {
				t.Fatalf("unix mismatch: got %d want %d", got.Unix(), tc.ExpectUnixSeconds)
			}
		})
	}
	for _, tc := range vec.InvalidParseCases {
		t.Run("invalid/"+tc.Name, func(t *testing.T) {
			if _, err := pocketuni.ParsePlatformTime(tc.Input, nil); err == nil {
				t.Fatalf("expected error for %q", tc.Input)
			}
		})
	}
	for _, tc := range vec.OffsetCases {
		t.Run("offset/"+tc.Name, func(t *testing.T) {
			got := pocketuni.EstimateClockOffset(time.UnixMilli(tc.RequestStartUnixMs), time.UnixMilli(tc.RequestEndUnixMs), tc.ServerTimestampSeconds)
			if got.Milliseconds() != tc.ExpectOffsetMs {
				t.Fatalf("offset mismatch: got %dms want %dms", got.Milliseconds(), tc.ExpectOffsetMs)
			}
		})
	}
}

func TestConformanceMaterials(t *testing.T) {
	var vec struct {
		Cases []struct {
			Name           string                        `json:"name"`
			Fields         []pocketuni.JoinMaterialField `json:"fields"`
			Answers        []pocketuni.MaterialAnswer    `json:"answers"`
			ExpectError    bool                          `json:"expectError"`
			ExpectPrepared []pocketuni.MaterialAnswer    `json:"expectPrepared"`
		} `json:"cases"`
	}
	loadVectorFile(t, "materials.json", &vec)

	for _, tc := range vec.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := pocketuni.PrepareMaterialAnswers(tc.Fields, tc.Answers)
			if tc.ExpectError {
				if err == nil {
					t.Fatalf("expected error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("PrepareMaterialAnswers failed: %v", err)
			}
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(tc.ExpectPrepared)
			if string(gotJSON) != string(wantJSON) {
				t.Fatalf("prepared answers mismatch:\n got: %s\nwant: %s", gotJSON, wantJSON)
			}
		})
	}
}
