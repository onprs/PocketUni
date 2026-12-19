// Command pocketuni-bridge 提供 PocketUni 跨语言单二进制桥接程序，
// 支持 HTTP / Unix Socket + SSE Sidecar 模式与 stdio NDJSON 子进程模式。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	pocketuni "github.com/onprs/PocketUni"
	"github.com/onprs/PocketUni/bridge"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) || errors.Is(err, context.Canceled) {
			return
		}
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printUsage(stdout)
		return nil
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:], stdout, stderr)
	case "stdio":
		return runStdio(args[1:], stdin, stdout, stderr)
	case "version", "-v", "--version":
		return runVersion(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printUsage(stdout)
		return nil
	default:
		return fmt.Errorf("未知子命令 %q，运行 pocketuni-bridge help 查看用法", args[0])
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `PocketUni 跨语言桥接服务（Sidecar / 子进程）

用法:
  pocketuni-bridge <子命令> [参数]

子命令:
  serve    启动 HTTP / Unix Socket + SSE Sidecar 服务
  stdio    启动逐行 JSON-Envelope (NDJSON) 子进程桥接模式
  version  显示构建与契约版本信息

示例:
  pocketuni-bridge serve --listen 127.0.0.1:18775
  pocketuni-bridge serve --listen unix:///tmp/pocketuni-bridge.sock
  pocketuni-bridge stdio
`)
}

func loadConfigArg(configPath, configJSON string) ([]byte, error) {
	if strings.TrimSpace(configJSON) != "" {
		return []byte(configJSON), nil
	}
	if strings.TrimSpace(configPath) != "" {
		data, err := os.ReadFile(configPath)
		if err != nil {
			return nil, fmt.Errorf("读取配置文件失败: %w", err)
		}
		return data, nil
	}
	return nil, nil
}

func runVersion(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonOut := fs.Bool("json", false, "以 JSON 输出")
	if err := fs.Parse(args); err != nil {
		return err
	}
	info := map[string]any{
		"api_version":   bridge.APIVersion,
		"abi_version":   bridge.ABIVersion,
		"sdk_version":   pocketuni.Version,
		"build_version": bridge.BuildVersion,
	}
	if *jsonOut {
		data, _ := json.MarshalIndent(info, "", "  ")
		fmt.Fprintln(stdout, string(data))
		return nil
	}
	fmt.Fprintf(stdout, "pocketuni-bridge %s (api=%s, abi=%d, sdk=%s)\n",
		bridge.BuildVersion, bridge.APIVersion, bridge.ABIVersion, pocketuni.Version)
	return nil
}

func runServe(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listenAddr := fs.String("listen", "127.0.0.1:18775", "监听地址，支持 host:port 或 unix:///path")
	token := fs.String("token", "", "Bearer 访问令牌")
	tokenEnv := fs.String("token-env", "POCKETUNI_BRIDGE_TOKEN", "读取访问令牌的环境变量名")
	configPath := fs.String("config", "", "RuntimeConfig JSON 文件路径")
	configJSON := fs.String("config-json", "", "内联 RuntimeConfig JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	resolvedToken := strings.TrimSpace(*token)
	if resolvedToken == "" && strings.TrimSpace(*tokenEnv) != "" {
		resolvedToken = strings.TrimSpace(os.Getenv(strings.TrimSpace(*tokenEnv)))
	}
	if !isLoopbackListen(*listenAddr) && resolvedToken == "" {
		return fmt.Errorf("监听非回环地址 %q 时必须通过 --token 或环境变量 %s 设置访问令牌", *listenAddr, *tokenEnv)
	}

	cfgBytes, err := loadConfigArg(*configPath, *configJSON)
	if err != nil {
		return err
	}
	bridgeSrv, err := newHTTPBridgeServer(cfgBytes, resolvedToken)
	if err != nil {
		return err
	}
	defer bridgeSrv.Close()

	ln, cleanup, err := listenAddress(*listenAddr)
	if err != nil {
		return err
	}
	defer cleanup()

	httpSrv := &http.Server{
		Handler:           bridgeSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		bridgeSrv.Close()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	fmt.Fprintf(stdout, "pocketuni-bridge listening on %s\n", ln.Addr().String())
	if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func runStdio(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("stdio", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "RuntimeConfig JSON 文件路径")
	configJSON := fs.String("config-json", "", "内联 RuntimeConfig JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfgBytes, err := loadConfigArg(*configPath, *configJSON)
	if err != nil {
		return err
	}
	srv, err := newStdioServer(cfgBytes, stdin, stdout)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.Run(ctx)
}
