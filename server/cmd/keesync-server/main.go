package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"keesync/server/internal/api"
	"keesync/server/internal/store"
	"keesync/server/internal/tlsutil"
	"keesync/server/internal/users"
)

const defaultPort = "8443"

// version is injected at build time via -ldflags "-X main.version=...".
var version = "0.1.0"

func main() {
	showVersion := flag.Bool("version", false, "print server version and exit")
	healthcheck := flag.Bool("healthcheck", false, "run container healthcheck against local server")
	printPairOnly := flag.Bool("pair", false, "print compact pairing QR code and URI for -user, then exit")
	issuePinOnly := flag.Bool("pair-pin", false, "generate a single-use 5-minute pairing PIN for -user, then exit")
	addUserName := flag.String("add-user", "", "create a new isolated family user and print their QR + PIN")
	listUsers := flag.Bool("list-users", false, "list all configured users")
	targetUser := flag.String("user", "", "target username for -pair / -pair-pin (defaults to KP_DEFAULT_USER or 'default')")
	flag.Parse()

	if *showVersion {
		fmt.Println("keesync-server", version)
		return
	}

	dataDir := envOr("KP_DATA_DIR", "/data")
	listenAddr := envOr("KP_LISTEN_ADDR", ":"+defaultPort)

	if *healthcheck {
		os.Exit(runHealthcheck(listenAddr, filepath.Join(dataDir, "config", "server.crt")))
	}

	advertiseHost := envOr("KP_ADVERTISE_HOST", "192.168.1.50:8443")
	lanSubnet := envOr("KP_LAN_SUBNET", "192.168.1.0/24")
	defaultUser := envOr("KP_DEFAULT_USER", "default")
	tokenOverride := os.Getenv("KP_TOKEN")
	maxHistory := envIntOr("KP_MAX_HISTORY", 50)
	maxBodyMB := int64(envIntOr("KP_MAX_BODY_MB", 100))

	configDir := filepath.Join(dataDir, "config")
	hosts := strings.Split(advertiseHost, ",")
	serverTLS, err := tlsutil.LoadOrGenerateCert(configDir, hosts)
	if err != nil {
		log.Fatalf("tls setup failed: %v", err)
	}

	userMgr := users.NewManager(configDir)
	defaultToken, err := userMgr.EnsureDefaultUser(defaultUser, tokenOverride)
	if err != nil {
		log.Fatalf("user setup failed: %v", err)
	}

	pinMgr := api.NewPinManager(configDir)
	primaryHost := compactHost(strings.TrimSpace(hosts[0]))
	verifyCode := formatVerifyCode(serverTLS.Fingerprint)

	if *listUsers {
		list, err := userMgr.ListUsers()
		if err != nil {
			log.Fatalf("list users failed: %v", err)
		}
		for _, u := range list {
			fmt.Println(u)
		}
		return
	}

	if u := strings.TrimSpace(*addUserName); u != "" {
		tok, err := userMgr.AddUser(u)
		if err != nil {
			log.Fatalf("add user %q failed: %v", u, err)
		}
		compactURI := buildCompactPairingURI(primaryHost, serverTLS.FingerprintB64, tok, lanSubnet)
		qrPath := filepath.Join(configDir, "pair-qr-"+u+".png")
		printPairingInfo(u, compactURI, primaryHost, verifyCode, qrPath)
		if pin, exp, err := pinMgr.GenerateForUser(u, 5*time.Minute); err == nil {
			printPinInfo(u, primaryHost, pin, verifyCode, exp)
		}
		return
	}

	selectedUser := strings.TrimSpace(*targetUser)
	if selectedUser == "" {
		selectedUser = defaultUser
	}

	if *issuePinOnly {
		if _, err := userMgr.GetToken(selectedUser); err != nil {
			log.Fatalf("user %q not found: %v", selectedUser, err)
		}
		pin, exp, err := pinMgr.GenerateForUser(selectedUser, 5*time.Minute)
		if err != nil {
			log.Fatalf("generate PIN failed: %v", err)
		}
		printPinInfo(selectedUser, primaryHost, pin, verifyCode, exp)
		return
	}

	if *printPairOnly {
		tok, err := userMgr.GetToken(selectedUser)
		if err != nil {
			log.Fatalf("user %q not found: %v", selectedUser, err)
		}
		compactURI := buildCompactPairingURI(primaryHost, serverTLS.FingerprintB64, tok, lanSubnet)
		qrPath := filepath.Join(configDir, "pair-qr-"+selectedUser+".png")
		printPairingInfo(selectedUser, compactURI, primaryHost, verifyCode, qrPath)
		return
	}

	// Normal server startup: print pairing info for default user + initial PIN
	compactURI := buildCompactPairingURI(primaryHost, serverTLS.FingerprintB64, defaultToken, lanSubnet)
	qrPath := filepath.Join(configDir, "pair-qr-"+defaultUser+".png")
	printPairingInfo(defaultUser, compactURI, primaryHost, verifyCode, qrPath)
	if pin, exp, err := pinMgr.GenerateForUser(defaultUser, 5*time.Minute); err == nil {
		printPinInfo(defaultUser, primaryHost, pin, verifyCode, exp)
	}

	ms := store.NewMulti(dataDir, maxHistory)
	pairCfg := &api.PairConfig{
		CertDER:     serverTLS.Certificate.Certificate[0],
		Fingerprint: serverTLS.Fingerprint,
		Subnet:      lanSubnet,
		PinManager:  pinMgr,
	}
	handler := api.NewServer(ms, userMgr, maxBodyMB, pairCfg)
	httpServer := &http.Server{
		Addr:              listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{serverTLS.Certificate},
		},
	}

	log.Printf("keesync-server listening on https://%s (data=%s, history=%d, multi-user=true)", listenAddr, dataDir, maxHistory)
	log.Printf("TLS SHA-256 fingerprint: %s", serverTLS.Fingerprint)

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpServer.ListenAndServeTLS("", "")
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("received %s, shutting down...", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}
}

func compactHost(raw string) string {
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	if h, p, err := net.SplitHostPort(raw); err == nil && p == defaultPort {
		return h
	}
	return raw
}

func formatVerifyCode(fpHex string) string {
	up := strings.ToUpper(fpHex)
	if len(up) >= 8 {
		return up[:4] + "-" + up[4:8]
	}
	return up
}

func buildCompactPairingURI(host, fpB64, token, subnet string) string {
	q := url.Values{}
	q.Set("h", host)
	q.Set("f", fpB64)
	q.Set("t", token)
	if subnet != "" {
		q.Set("s", subnet)
	}
	return "keesync://pair?" + q.Encode()
}

func printPairingInfo(user, compactURI, host, verifyCode, qrPNGPath string) {
	fmt.Println("================================================================")
	fmt.Printf("QR PAIRING for user [%s] (scan with phone camera):\n", user)
	if qr, err := qrcode.New(compactURI, qrcode.Low); err == nil {
		fmt.Print(qr.ToSmallString(false))
		if err := qr.WriteFile(384, qrPNGPath); err == nil {
			fmt.Printf("QR image saved to: %s\n", qrPNGPath)
		}
	}
	fmt.Println()
	fmt.Printf("COMPACT URI (%d chars):\n  %s\n\n", len(compactURI), compactURI)
	fmt.Println("DESKTOP CLI PAIRING:")
	fmt.Printf("  keesync pair \"%s\" --db main --file /path/to/database.kdbx\n", compactURI)
	fmt.Printf("SERVER VERIFY CODE: %s (host: %s, user: %s)\n", verifyCode, host, user)
	fmt.Println("================================================================")
}

func printPinInfo(user, host, pin, verifyCode string, exp time.Time) {
	fmt.Println("----------------------------------------------------------------")
	fmt.Printf("SHORT PIN PAIRING for user [%s] (single-use, valid until %s):\n", user, exp.Local().Format("15:04:05"))
	fmt.Printf("  Server:      %s\n", host)
	fmt.Printf("  PIN:         %s\n", pin)
	fmt.Printf("  Verify code: %s\n", verifyCode)
	fmt.Printf("  Re-issue:    keesync-server -pair-pin -user %s\n", user)
	fmt.Println("  Add family:  keesync-server -add-user <name>")
	fmt.Println("----------------------------------------------------------------")
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envIntOr(k string, def int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func runHealthcheck(listenAddr, certPath string) int {
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil || port == "" {
		port = defaultPort
	}
	pemBytes, err := os.ReadFile(certPath)
	if err != nil {
		return 1
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return 1
	}
	cli := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS13,
				RootCAs:    pool,
			},
		},
	}
	resp, err := cli.Get("https://127.0.0.1:" + port + "/v1/health")
	if err != nil {
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
