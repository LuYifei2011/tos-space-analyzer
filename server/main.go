package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	tosapp "github.com/LuYifei2011/tos-app-kit/go"
	nasfiles "github.com/LuYifei2011/tos-app-kit/go/files"
	appconfig "tos-space-analyzer"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	config := appconfig.Load()

	dev := flag.Bool("dev", false, "use loopback development mode without TOS login")
	listen := flag.String("listen", "127.0.0.1:18947", "development listener")
	web := flag.String("web", "dist", "development static web directory")
	devRoot := flag.String("files-root", "", "directory exposed in local development only")
	flag.Parse()
	if *devRoot != "" {
		if !*dev {
			return fmt.Errorf("--files-root requires --dev")
		}
		resolved, err := filepath.EvalSymlinks(*devRoot)
		if err != nil {
			return err
		}
		*devRoot, err = filepath.Abs(resolved)
		if err != nil {
			return err
		}
		info, err := os.Stat(*devRoot)
		if err != nil || !info.IsDir() || *devRoot == "/" {
			return fmt.Errorf("select a dedicated development directory")
		}
	}
	var listener net.Listener
	var err error
	if *dev {
		listener, err = tosapp.ListenLoopback(*listen)
	} else {
		if err := tosapp.RequireNonRoot(); err != nil {
			return err
		}
		listener, err = tosapp.SystemdListener()
	}
	if err != nil {
		return err
	}
	files, err := nasfiles.NewHandler(nasfiles.Options{AppID: config.ID})
	if err != nil {
		return err
	}
	defer files.Close()
	client := tosapp.NewPlatformClient()
	defer client.CloseIdleConnections()
	app := &application{files: files, client: client, devRoot: *devRoot, config: config, web: *web, dev: *dev, verify: verifySession(client)}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go app.jobs.reap(ctx)
	log.Printf("%s %s listening on %s (development=%t)", config.ID, config.Version, listener.Addr(), *dev)
	return tosapp.Serve(ctx, tosapp.NewHTTPServer(app), listener, tosapp.ServeOptions{BeforeShutdown: func() {
		app.jobs.mu.Lock()
		defer app.jobs.mu.Unlock()
		for _, s := range app.jobs.jobs {
			app.jobs.retire(s)
		}
	}})
}
