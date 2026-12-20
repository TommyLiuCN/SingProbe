package main

import (
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type config struct {
	addr, dbPath, origin, keyPath string
	demo, check, version          bool
}

func parseFlags() config {
	var c config
	addr := os.Getenv("SP_ADDR")
	if addr == "" {
		addr = "127.0.0.1:9000"
	}
	flag.StringVar(&c.addr, "addr", addr, "HTTP 监听地址 (SP_ADDR)")
	flag.StringVar(&c.dbPath, "db", os.Getenv("SP_DB"), "SQLite 文件 (SP_DB)，默认 data/singprobe.db 或 data/demo.db")
	flag.StringVar(&c.origin, "origin", os.Getenv("SP_PUBLIC_ORIGIN"), "公开访问源，反代 HTTPS 必填 (SP_PUBLIC_ORIGIN)")
	flag.StringVar(&c.keyPath, "key-file", os.Getenv("SP_KEY_FILE"), "32 字节通知加密密钥文件，默认数据库路径加 .key")
	flag.BoolVar(&c.demo, "demo", false, "运行独立模拟环境，不连接真实探针，不发送通知")
	flag.BoolVar(&c.check, "check", false, "检查本机控制端健康状态后退出")
	flag.BoolVar(&c.version, "version", false, "输出版本后退出")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if c.dbPath == "" {
		c.dbPath = "data/singprobe.db"
		if c.demo {
			c.dbPath = "data/demo.db"
		}
	}
	if c.keyPath == "" {
		c.keyPath = c.dbPath + ".key"
	}
	return c
}

func password() (string, error) {
	value := os.Getenv("SP_ADMIN_PASSWORD")
	if path := os.Getenv("SP_ADMIN_PASSWORD_FILE"); path != "" {
		if value != "" {
			return "", errors.New("管理员密码请仅配置 SP_ADMIN_PASSWORD 或 SP_ADMIN_PASSWORD_FILE 之一")
		}
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 131))
		if err != nil {
			return "", err
		}
		value = strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	}
	if len(value) < 12 || len(value) > 128 || strings.ContainsAny(value, "\r\n\x00") || strings.TrimSpace(value) != value {
		return "", errors.New("请设置 SP_ADMIN_PASSWORD_FILE 或 SP_ADMIN_PASSWORD，使用 12 至 128 字节单行口令，首尾不能含空白")
	}
	return value, nil
}

// loadKey never overwrites or silently replaces a bad key. Creation uses an
// exclusive open. Users can also provision a read-only 32-byte random file.
func loadKey(path string, canCreate bool) ([]byte, error) {
	f, err := os.Open(path)
	if err == nil {
		defer f.Close()
		key, err := io.ReadAll(io.LimitReader(f, 33))
		if err != nil {
			return nil, err
		}
		if len(key) != 32 {
			return nil, errors.New("通知密钥文件必须恰好包含 32 字节原始数据")
		}
		return key, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	if !canCreate {
		return nil, errors.New("已有加密通知配置，请先从备份恢复原密钥文件")
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	rand.Read(key)
	f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(key); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return nil, fmt.Errorf("写入通知密钥文件失败: %w", err)
	}
	return key, closeErr
}
