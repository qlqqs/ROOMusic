package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/qlqq/roomusic/backend/internal/devices/fakerenderer"
	"golang.org/x/sync/errgroup"
)

func main() {
	var opts fakerenderer.Options
	addr := flag.String("addr", "0.0.0.0:0", "首台渲染器的 HTTP 监听地址，端口为 0 时自动分配")
	sonos := flag.Bool("sonos", false, "启动两个 Sonos 家庭，含立体声从箱和 AirPlay 公告")
	noNext := flag.Bool("sonos-no-set-next", false, "模拟不支持设置下一曲的 Sonos 固件")
	flag.StringVar(&opts.Name, "name", "ROOMusic 假渲染器", "设备名称")
	flag.StringVar(&opts.RelTime, "rel-time", "normal", "播放位置行为 normal 或 zero")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	devices := []fakerenderer.Options{opts}
	if *sonos {
		modern := &fakerenderer.Household{ID: "Sonos_fake_S2"}
		classic := &fakerenderer.Household{ID: "Sonos_fake_S1"}
		const living = "RINCON_02000000000101400"
		devices = nil
		for _, room := range []fakerenderer.SonosRoom{
			{UUID: living, Name: "客厅", Model: "Sonos Era 100", ModelNumber: "S41", Generation: "S2", AirPlayID: "02:00:00:00:00:01"},
			{UUID: "RINCON_02000000000201400", Name: "客厅右", Model: "Sonos Era 100", Generation: "S2", StereoOf: living},
			{UUID: "RINCON_02000000000301400", Name: "书房", Model: "Sonos Era 300", Generation: "S2", AirPlayID: "02:00:00:00:00:03"},
			{UUID: "RINCON_02000000000401400", Name: "旧系统", Model: "Play:1", Generation: "S1"},
		} {
			room.DisableSetNext = *noNext
			household := modern
			if room.Generation == "S1" {
				household = classic
			}
			devices = append(devices, fakerenderer.Options{Sonos: &room, Household: household, RelTime: opts.RelTime})
		}
	}
	group, ctx := errgroup.WithContext(ctx)
	for i, d := range devices {
		r, err := fakerenderer.New(d)
		if err != nil {
			log.Fatal(err)
		}
		bind := *addr
		if i > 0 {
			host, _, err := net.SplitHostPort(bind)
			if err != nil {
				log.Fatal(err)
			}
			bind = net.JoinHostPort(host, "0")
		}
		l, err := net.Listen("tcp4", bind)
		if err != nil {
			log.Fatal(err)
		}
		group.Go(func() error { return r.Serve(ctx, l, func(base string) { fmt.Println(base) }) })
	}
	if err := group.Wait(); err != nil {
		log.Fatal(err)
	}
}
