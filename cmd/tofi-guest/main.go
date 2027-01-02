package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/JackZhao98/tofibot/internal/computer"
	"github.com/JackZhao98/tofibot/internal/computer/guest"
)

func main() {
	root := flag.String("workspace", guest.DefaultRoot, "persistent guest workspace root")
	port := flag.Uint("port", guest.VsockPort, "AF_VSOCK port")
	maxDesktop := flag.Int("max-desktops", guest.DefaultDesktop, "maximum simultaneous Bot desktops")
	idleTimeout := flag.Duration("desktop-idle-timeout", computer.GuestDesktopIdleTimeout, "automatically stop an idle Bot desktop (0 disables cleanup)")
	clockSync := flag.Bool("clock-sync", false, "run only the root wall-clock setter the host uses after a snapshot restore")
	maxBrowserTabs := flag.Int("max-browser-tabs", guest.DefaultMaxBrowserTabs, "maximum open page tabs in the shared Chrome; the least recently used tab closes beyond it (0 disables)")
	listen := flag.String("listen", "vsock", `listener: "vsock" (Firecracker VM) or "tcp://HOST:PORT" (E2B; every route except GET /health needs a bearer token)`)
	tokenFile := flag.String("token-file", "", "file holding the bearer token (required with --listen tcp://; read on every request)")
	flag.Parse()
	spec, err := guest.ParseListen(*listen, *tokenFile)
	if err != nil && !*clockSync {
		log.Fatal(err)
	}
	if *clockSync {
		if os.Geteuid() != 0 {
			log.Fatal("tofi-guest --clock-sync must run as root")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := guest.ServeClockSync(ctx, guest.ClockSyncPort); err != nil && ctx.Err() == nil {
			log.Fatal(err)
		}
		return
	}
	if os.Geteuid() != 1000 || os.Getegid() != 1000 {
		log.Fatalf("tofi-guest must run as the provisioned non-root uid/gid 1000 (got %d/%d)", os.Geteuid(), os.Getegid())
	}
	svc, err := guest.NewWithIdleTimeout(*root, *maxDesktop, *idleTimeout)
	if err != nil {
		log.Fatal(err)
	}
	svc.SetMaxBrowserTabs(*maxBrowserTabs)
	svc.SetShutdownHook(func(context.Context) error {
		// The response is written before this hook starts. PID 1 owns poweroff;
		// this unprivileged process only exits after flushing its HTTP socket.
		time.Sleep(250 * time.Millisecond)
		_ = exec.Command("sync").Run()
		os.Exit(0)
		return nil
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if spec.TCP() {
		err = svc.ServeTCP(ctx, spec.Addr, spec.TokenFile)
	} else {
		err = svc.ListenAndServe(ctx, uint32(*port))
	}
	if err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
