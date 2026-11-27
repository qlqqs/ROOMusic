package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/qlqq/roomusic/backend/internal/app"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

func trialSocket(data string) string { return filepath.Join(data, ".runtime", "fill-trial.sock") }

// 只有数据目录拥有者可使用此入口；不在对外 HTTP 路由中注册试填。
func serveFillTrial(ctx context.Context, data string, a *app.App) error {
	name := trialSocket(data)
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	stat, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !stat.IsDir() || stat.Mode().Perm()&0077 != 0 {
		return errors.New("试填运行目录需要私有权限")
	}
	listen := func() (net.Listener, error) { return net.Listen("unix", name) }
	l, err := listen()
	if errors.Is(err, syscall.EADDRINUSE) {
		// 仅回收被强杀留下的套接字。活动实例仍持有自己的监听。
		conn, dialErr := net.DialTimeout("unix", name, time.Second)
		if dialErr == nil {
			conn.Close()
			return err
		}
		if errors.Is(dialErr, syscall.ECONNREFUSED) {
			if info, e := os.Lstat(name); e == nil && info.Mode()&os.ModeSocket != 0 {
				if e = os.Remove(name); e != nil {
					return e
				}
				l, err = listen()
			}
		}
	}
	if err != nil {
		return err
	}
	server := &http.Server{Handler: http.HandlerFunc(a.ServeFillTrial), ReadHeaderTimeout: 5 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() { <-ctx.Done(); server.Close() }()
	go server.Serve(l)
	return nil
}

func runFillTrial(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	opts := app.FillOptions{}
	flags := flag.NewFlagSet("roomusic curation fill-trial", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.IntVar(&opts.Limit, "limit", 50, "最多选取的目录范围数")
	flags.IntVar(&opts.Batch, "batch", 8, "每批目录范围数")
	flags.BoolVar(&opts.Probe, "probe-hints", false, "向 MusicBrainz 只读核对查询线索")
	out := flags.String("out", fmt.Sprintf("fill-trial-%d.json", time.Now().UnixNano()), "数据目录内的新报告文件")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || opts.Limit < 1 || opts.Batch < 1 {
		fmt.Fprintln(stderr, "limit 和 batch 必须为正数，且不能有额外参数")
		return 2
	}
	data := config.DataDirectory()
	dest := *out
	if filepath.IsAbs(dest) {
		abs, err := filepath.Abs(data)
		if err != nil {
			return 1
		}
		dest, err = filepath.Rel(abs, dest)
		if err != nil {
			return 2
		}
	}
	if !filepath.IsLocal(dest) || dest == "." {
		fmt.Fprintln(stderr, "报告路径必须在数据目录内")
		return 2
	}
	root, err := os.OpenRoot(data)
	if err != nil {
		fmt.Fprintln(stderr, "无法打开数据目录")
		return 1
	}
	defer root.Close()
	file, err := root.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		fmt.Fprintln(stderr, "创建报告失败，请指定数据目录下的新文件")
		return 1
	}
	saved := false
	defer func() {
		file.Close()
		if !saved {
			root.Remove(dest)
		}
	}()
	payload, err := json.Marshal(opts)
	if err != nil {
		return 1
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", trialSocket(data))
	}}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://roomusic/fill-trial", bytes.NewReader(payload))
	if err != nil {
		return 1
	}
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		fmt.Fprintln(stderr, "无法连接运行中实例的试填套接字")
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		fmt.Fprintln(stderr, strings.TrimSpace(string(msg)))
		return 1
	}
	var report app.FillReport
	if err = json.NewDecoder(resp.Body).Decode(&report); err != nil {
		fmt.Fprintln(stderr, "报告传输未完成")
		return 1
	}
	enc := json.NewEncoder(file)
	enc.SetIndent("", "  ")
	if err = enc.Encode(report); err != nil {
		fmt.Fprintln(stderr, "写报告失败")
		return 1
	}
	if err = file.Close(); err != nil {
		fmt.Fprintln(stderr, "关闭报告失败")
		return 1
	}
	saved = true
	if err = json.NewEncoder(stdout).Encode(report.Summary); err != nil {
		return 1
	}
	for _, a := range report.Albums {
		if a.Error != "" {
			fmt.Fprintln(stderr, "有项目未得到有效模型答复，详见报告")
			return 1
		}
	}
	return 0
}
