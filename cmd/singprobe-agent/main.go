// Command singprobe-agent runs a single Linux VPS probe.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/singprobe/singprobe/internal/agent"
	"github.com/singprobe/singprobe/internal/model"
)

func main() {
	var cfg agent.Config
	flag.StringVar(&cfg.Server, "server", os.Getenv("SP_AGENT_SERVER"), "控制端 HTTPS 源，例如 https://probe.example.com")
	flag.StringVar(&cfg.TokenFile, "token-file", os.Getenv("SP_AGENT_TOKEN_FILE"), "只包含本节点密钥的文件，心跳前重读")
	flag.StringVar(&cfg.Allow, "allow", os.Getenv("SP_AGENT_ALLOW"), "逗号分隔的授权主机或 host:port，默认为空")
	state := os.Getenv("SP_AGENT_STATE")
	if state == "" {
		state = "./singprobe-agent-state.json"
	}
	flag.StringVar(&cfg.State, "state", state, "吞吐限频状态文件")
	version := flag.Bool("version", false, "输出探针版本后退出")
	flag.Parse()
	if *version {
		fmt.Println("singprobe-agent", model.Version)
		return
	}
	if flag.NArg() != 0 {
		log.Fatal("不接受位置参数，请使用 -help 查看用法")
	}
	if cfg.TokenFile == "" {
		cfg.Token = os.Getenv("SP_AGENT_TOKEN")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := agent.Run(ctx, cfg, log.Default()); err != nil {
		log.Fatal(err)
	}
}
