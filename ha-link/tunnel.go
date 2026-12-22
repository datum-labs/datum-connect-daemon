package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	connect "go.datum.net/connect-go"
	"go.datum.net/connect-go/credential"
	"go.datum.net/connect-go/masque"
	"go.datum.net/connect-go/netstack"
)

// startTunnel brings the device onto the network and returns its userspace
// stack. The tunnel runs until ctx ends.
func startTunnel(ctx context.Context, cancel context.CancelFunc, log *slog.Logger, seed []byte, cfg Config) (*netstack.Device, error) {
	cred, err := credential.NewConnectorKey(credential.ConnectorKeyConfig{Seed: seed, KeyID: publicKeyHex(seed), VPC: cfg.VPC})
	if err != nil {
		return nil, err
	}
	client, err := connect.New(connect.Config{
		MASQUE:     masque.Config{Authority: cfg.Authority, VPC: cfg.VPC},
		Credential: cred,
		Logger:     log,
	})
	if err != nil {
		return nil, err
	}
	dev, err := netstack.New(netstack.Options{})
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-client.Events():
				log.Info("tunnel", "state", ev.State, "transport", ev.Path.Transport, "address", ev.Network.Address, "err", ev.Err)
				if ev.State == connect.StateUp || ev.State == connect.StateFallback {
					if err := dev.Apply(ev.Network); err != nil {
						log.Error("apply network", "err", err)
						cancel()
					}
				}
			}
		}
	}()
	go func() {
		err := client.Run(ctx, dev)
		log.Info("tunnel stopped", "err", err)
		cancel()
	}()
	go func() {
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s := client.Stats()
				log.Info("stats", "state", client.State(), "bytes_in", s.BytesIn, "bytes_out", s.BytesOut, "reconnects", s.Reconnects, "dropped", s.Dropped)
			}
		}
	}()
	return dev, nil
}

func setup(fl *flag.FlagSet, args []string) (*slog.Logger, []byte, Config, context.Context, context.CancelFunc, error) {
	keyPath := fl.String("key", "connector.key", "this device's key file")
	cfgPath := fl.String("config", "ha-link.json", "device config written by enroll")
	debug := fl.Bool("debug", false, "debug logging")
	_ = fl.Parse(args)
	lvl := slog.LevelInfo
	if *debug {
		lvl = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
	seed, err := loadOrCreateKey(*keyPath, false)
	if err != nil {
		return nil, nil, Config{}, nil, nil, err
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		return nil, nil, Config{}, nil, nil, err
	}
	if cfg.PublicKey != "" && cfg.PublicKey != publicKeyHex(seed) {
		return nil, nil, Config{}, nil, nil, fmt.Errorf("config %s was enrolled for key %s, not this key", *cfgPath, cfg.PublicKey)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	log.Info("ha-link", "connector", cfg.Connector, "network", cfg.Network, "location", cfg.Location, "address", cfg.Address, "contract", connect.ContractVersion)
	return log, seed, cfg, ctx, cancel, nil
}

// serve: listen on the device's network address and forward each connection
// to a local target, e.g. Home Assistant.
func cmdServe(args []string) error {
	fl := flag.NewFlagSet("serve", flag.ExitOnError)
	port := fl.Int("port", 80, "port to listen on inside the network")
	forward := fl.String("forward", "127.0.0.1:80", "local host:port to forward to")
	log, seed, cfg, ctx, cancel, err := setup(fl, args)
	if err != nil {
		return err
	}
	defer cancel()
	dev, err := startTunnel(ctx, cancel, log, seed, cfg)
	if err != nil {
		return err
	}
	defer dev.Close()
	ln, err := dev.ListenTCP(netip.AddrPortFrom(netip.Addr{}, uint16(*port)))
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); ln.Close() }()
	log.Info("serving inside the network", "listen", fmt.Sprintf("[%s]:%d", cfg.Address, *port), "forward", *forward)
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go func() {
			t, err := net.DialTimeout("tcp", *forward, 5*time.Second)
			if err != nil {
				log.Error("forward dial", "to", *forward, "err", err)
				c.Close()
				return
			}
			log.Info("connection", "from", c.RemoteAddr(), "to", *forward)
			splice(c, t)
		}()
	}
}

// local: listen on this machine and forward each connection into the
// network, e.g. localhost:8123 -> Home Assistant's network address.
func cmdLocal(args []string) error {
	fl := flag.NewFlagSet("local", flag.ExitOnError)
	listen := fl.String("listen", "127.0.0.1:8123", "local address to listen on")
	to := fl.String("to", "", "[address]:port inside the network to forward to")
	log, seed, cfg, ctx, cancel, err := setup(fl, args)
	if err != nil {
		return err
	}
	defer cancel()
	if *to == "" {
		return fmt.Errorf("local needs -to [address]:port")
	}
	dev, err := startTunnel(ctx, cancel, log, seed, cfg)
	if err != nil {
		return err
	}
	defer dev.Close()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); ln.Close() }()
	log.Info("forwarding", "listen", *listen, "to", *to)
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go func() {
			dctx, dcancel := context.WithTimeout(ctx, 15*time.Second)
			defer dcancel()
			t, err := dev.DialContext(dctx, "tcp", *to)
			if err != nil {
				log.Error("dial into network", "to", *to, "err", err)
				c.Close()
				return
			}
			splice(c, t)
		}()
	}
}

// splice copies both ways and half-closes, so WebSockets and long streams work.
func splice(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		buf := make([]byte, 64*1024)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				if _, werr := dst.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.Close()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	<-done
	a.Close()
	b.Close()
}
