package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
)

type stdioServer struct {
	eng          *bridge.Engine
	maxLineBytes int
	stdin        io.Reader
	stdout       io.Writer
	writeMu      sync.Mutex
	wg           sync.WaitGroup
}

func newStdioServer(configJSON []byte, stdin io.Reader, stdout io.Writer) (*stdioServer, error) {
	srv := &stdioServer{
		maxLineBytes: maxBridgeRequestBytes,
		stdin:        stdin,
		stdout:       stdout,
	}
	eng, err := bridge.NewEngine(configJSON, bridge.HostHooks{
		EventSink: bridge.EventSinkFunc(func(eventJSON []byte) {
			_ = srv.writeRawLine(wrapStdioEvent(eventJSON))
		}),
	})
	if err != nil {
		return nil, err
	}
	srv.eng = eng
	return srv, nil
}

func wrapStdioEvent(eventJSON []byte) []byte {
	out, _ := json.Marshal(struct {
		APIVersion string          `json:"api_version"`
		Event      json.RawMessage `json:"event"`
	}{
		APIVersion: bridge.APIVersion,
		Event:      json.RawMessage(bytes.Clone(eventJSON)),
	})
	return out
}

func (s *stdioServer) writeRawLine(line []byte) error {
	buf := make([]byte, len(line)+1)
	copy(buf, line)
	buf[len(line)] = '\n'
	s.writeMu.Lock()
	_, err := s.stdout.Write(buf)
	s.writeMu.Unlock()
	return err
}

type readLineResult struct {
	line    []byte
	tooLong bool
	err     error
}

func (s *stdioServer) Run(ctx context.Context) error {
	defer func() {
		s.eng.Close()
		s.wg.Wait()
	}()

	reader := bufio.NewReaderSize(s.stdin, 256<<10)
	lines := make(chan readLineResult, 1)
	go func() {
		defer close(lines)
		for {
			line, tooLong, err := readBoundedLine(reader, s.maxLineBytes)
			select {
			case lines <- readLineResult{line: line, tooLong: tooLong, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case res, ok := <-lines:
			if !ok {
				s.wg.Wait()
				return nil
			}
			if res.tooLong {
				resp := bridge.MarshalError("", bridge.NewError(pocketuni.CodePayloadTooLarge, "单行请求超过最大字节上限", http.StatusRequestEntityTooLarge, false))
				_ = s.writeRawLine(resp)
			} else if trimmed := bytes.TrimSpace(res.line); len(trimmed) > 0 {
				reqCopy := bytes.Clone(trimmed)
				var peek struct {
					Method string `json:"method"`
				}
				_ = json.Unmarshal(reqCopy, &peek)
				if peek.Method == "bridge.cancel" {
					// 取消指令同步立即执行，避免排队阻塞。
					resp := s.eng.Invoke(ctx, reqCopy)
					_ = s.writeRawLine(resp)
				} else {
					s.wg.Add(1)
					go func(payload []byte) {
						defer s.wg.Done()
						resp := s.eng.Invoke(ctx, payload)
						_ = s.writeRawLine(resp)
					}(reqCopy)
				}
			}
			if res.err == io.EOF {
				s.wg.Wait()
				return nil
			}
			if res.err != nil {
				return res.err
			}
		}
	}
}

func readBoundedLine(r *bufio.Reader, limit int) (line []byte, tooLong bool, err error) {
	var buf []byte
	for {
		frag, readErr := r.ReadSlice('\n')
		if !tooLong {
			chunk := frag
			if readErr == nil && len(chunk) > 0 && chunk[len(chunk)-1] == '\n' {
				chunk = chunk[:len(chunk)-1]
				if len(chunk) > 0 && chunk[len(chunk)-1] == '\r' {
					chunk = chunk[:len(chunk)-1]
				}
			}
			if len(buf)+len(chunk) > limit {
				tooLong = true
				buf = nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		if readErr == bufio.ErrBufferFull {
			continue
		}
		return buf, tooLong, readErr
	}
}
