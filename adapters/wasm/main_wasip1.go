//go:build wasip1

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
)

const maxWASMLineBytes int64 = 64 << 20

func main() {
	eng, err := newComputeEngine()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer eng.Close()

	reader := bufio.NewReaderSize(os.Stdin, 256<<10)
	writer := bufio.NewWriter(os.Stdout)
	for {
		line, tooLong, err := readLineBounded(reader, maxWASMLineBytes)
		if tooLong {
			resp := bridge.MarshalError("", bridge.NewError(pocketuni.CodePayloadTooLarge, "单行请求超过最大字节上限", http.StatusRequestEntityTooLarge, false))
			_, _ = writer.Write(resp)
			_ = writer.WriteByte('\n')
			_ = writer.Flush()
		} else if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			resp := invokeCompute(eng, trimmed)
			_, _ = writer.Write(resp)
			_ = writer.WriteByte('\n')
			_ = writer.Flush()
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

func readLineBounded(r *bufio.Reader, maxBytes int64) ([]byte, bool, error) {
	var buf []byte
	tooLong := false
	for {
		frag, err := r.ReadSlice('\n')
		if !tooLong {
			if int64(len(buf)+len(frag)) > maxBytes {
				tooLong = true
				buf = nil
			} else {
				buf = append(buf, frag...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return buf, tooLong, err
	}
}
