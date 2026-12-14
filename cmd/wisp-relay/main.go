package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"wisp/internal/relay"
)

const version = "2"

func main() {
	listen := flag.String("listen", "10.9.9.1:51822", "адрес и порт (внутри VPN)")
	data := flag.String("data", "/var/lib/wisp-relay", "папка для писем")
	ttlDays := flag.Int("ttl-days", 30, "сколько дней хранить неполученные письма")
	showVersion := flag.Bool("version", false, "показать версию")
	public := flag.String("https-listen", "", "optional TLS mailbox address")
	cert := flag.String("tls-cert", "", "TLS certificate chain")
	key := flag.String("tls-key", "", "TLS private key")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}

	cfg := relay.DefaultConfig(*data)
	cfg.DeviceDir = "/var/lib/wisp-devices"
	cfg.TTL = time.Duration(*ttlDays) * 24 * time.Hour
	srv, err := relay.New(cfg)
	if err != nil {
		log.Fatalf("storage: %v", err)
	}

	var ln net.Listener
	for {
		ln, err = net.Listen("tcp", *listen)
		if err == nil {
			break
		}
		log.Printf("waiting for %s: %v", *listen, err)
		time.Sleep(5 * time.Second)
	}
	log.Printf("wisp-relay %s listening on %s, data in %s, keeping mail for %d days", version, *listen, *data, *ttlDays)

	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       60 * time.Second,
	}

	var external *http.Server
	if *public != "" {
		external = &http.Server{Addr: *public, Handler: srv.RestrictedHandler(), TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 5 * time.Minute, WriteTimeout: 5 * time.Minute, IdleTimeout: 60 * time.Second}
		go func() {
			if err := external.ListenAndServeTLS(*cert, *key); err != nil && err != http.ErrServerClosed {
				log.Fatalf("TLS mailbox: %v", err)
			}
		}()
	}
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for range t.C {
			if n := srv.Cleanup(); n > 0 {
				log.Printf("removed %d expired messages", n)
			}
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if external != nil {
			_ = external.Shutdown(ctx)
		}
		_ = hs.Shutdown(ctx)
	}()

	if err := hs.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("serve: %v", err)
	}
}
