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

	"keelan/server/internal/api"
	"keelan/server/internal/store"
	"keelan/server/internal/tlsutil"
	"keelan/server/internal/users"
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
		fmt.Println("keelan-server", version)
		return
	}

	dataDir := envOr("KP_DATA_DIR", "/data")
	listenAddr := envOr("KP_LISTEN_ADDR", ":"+defaultPort)

	if *healthcheck {
		os.Exit(runHealthcheck(listenAddr, filepath.Join(dataDir, "config", "server.crt")))
	}

	detectedHost, detectedSubnet := detectLANHostAndSubnet(portFromListenAddr(listenAddr))
	advertiseHost := envOr("KP_ADVERTISE_HOST", detectedHost)
	lanSubnet := envOr("KP_LAN_SUBNET", detectedSubnet)
	defaultUser := strings.TrimSpace(os.Getenv("KP_DEFAULT_USER"))
	tokenOverride := os.Getenv("KP_TOKEN")
	adminPassword := strings.TrimSpace(os.Getenv("KP_ADMIN_PASSWORD"))
	allowRegister := envBoolOr("KP_ALLOW_REGISTER", true)
	maxUsers := envIntOr("KP_MAX_USERS", 50)
	maxHistory := envIntOr("KP_MAX_HISTORY", 50)
	maxBodyMB := int64(envIntOr("KP_MAX_BODY_MB", 100))

	configDir := filepath.Join(dataDir, "config")
	hosts := strings.Split(advertiseHost, ",")
	serverTLS, err := tlsutil.LoadOrGenerateCert(configDir, hosts)
	if err != nil {
		log.Fatalf("tls setup failed: %v", err)
	}

	userMgr := users.NewManager(configDir)
	var defaultToken string
	if defaultUser != "" || tokenOverride != "" {
		if defaultUser == "" {
			defaultUser = "default"
		}
		defaultToken, err = userMgr.EnsureDefaultUser(defaultUser, tokenOverride)
		if err != nil {
			log.Fatalf("user setup failed: %v", err)
		}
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

	// Normal server startup: print pairing info if a default user was configured
	if defaultUser != "" && defaultToken != "" {
		compactURI := buildCompactPairingURI(primaryHost, serverTLS.FingerprintB64, defaultToken, lanSubnet)
		qrPath := filepath.Join(configDir, "pair-qr-"+defaultUser+".png")
		printPairingInfo(defaultUser, compactURI, primaryHost, verifyCode, qrPath)
		if pin, exp, err := pinMgr.GenerateForUser(defaultUser, 5*time.Minute); err == nil {
			printPinInfo(defaultUser, primaryHost, pin, verifyCode, exp)
		}
	}

	ms := store.NewMulti(dataDir, maxHistory)
	pairCfg := &api.PairConfig{
		Version:        version,
		ConfigDir:      configDir,
		CertDER:        serverTLS.Certificate.Certificate[0],
		Fingerprint:    serverTLS.Fingerprint,
		FingerprintB64: serverTLS.FingerprintB64,
		AdvertiseHost:  primaryHost,
		Subnet:         lanSubnet,
		PinManager:     pinMgr,
		AdminPassword:  adminPassword,
		AllowRegister:  allowRegister,
		MaxUsers:       maxUsers,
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

	log.Printf("keelan-server %s listening on https://%s (host=%s, subnet=%s, register=%v, admin_ui=%v)",
		version, listenAddr, primaryHost, lanSubnet, allowRegister, adminPassword != "")
	log.Printf("TLS verify code: %s (SHA-256: %s)", verifyCode, serverTLS.Fingerprint)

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
	return "keelan://pair?" + q.Encode()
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
	fmt.Printf("  keelan pair \"%s\" --db main --file /path/to/database.kdbx\n", compactURI)
	fmt.Printf("SERVER VERIFY CODE: %s (host: %s, user: %s)\n", verifyCode, host, user)
	fmt.Println("================================================================")
}

func printPinInfo(user, host, pin, verifyCode string, exp time.Time) {
	fmt.Println("----------------------------------------------------------------")
	fmt.Printf("SHORT PIN PAIRING for user [%s] (single-use, valid until %s):\n", user, exp.Local().Format("15:04:05"))
	fmt.Printf("  Server:      %s\n", host)
	fmt.Printf("  PIN:         %s\n", pin)
	fmt.Printf("  Verify code: %s\n", verifyCode)
	fmt.Printf("  Re-issue:    keelan-server -pair-pin -user %s\n", user)
	fmt.Println("  Add family:  keelan-server -add-user <name>")
	fmt.Println("----------------------------------------------------------------")
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func portFromListenAddr(listenAddr string) string {
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil || port == "" {
		return defaultPort
	}
	return port
}

// detectLANHostAndSubnet inspects non-loopback network interfaces to find a private LAN IPv4
// address and its CIDR subnet, falling back to 192.168.1.50:<port> and 192.168.1.0/24.
func detectLANHostAndSubnet(port string) (string, string) {
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			low := strings.ToLower(iface.Name)
			if strings.HasPrefix(low, "docker") || strings.HasPrefix(low, "br-") ||
				strings.HasPrefix(low, "veth") || strings.HasPrefix(low, "virbr") ||
				strings.HasPrefix(low, "tailscale") || strings.HasPrefix(low, "wg") {
				continue
			}
			addrs, aerr := iface.Addrs()
			if aerr != nil {
				continue
			}
			for _, a := range addrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				ip4 := ipNet.IP.To4()
				if ip4 == nil || !ip4.IsPrivate() {
					continue
				}
				netIP := ip4.Mask(ipNet.Mask)
				ones, _ := ipNet.Mask.Size()
				subnet := fmt.Sprintf("%s/%d", netIP.String(), ones)
				return net.JoinHostPort(ip4.String(), port), subnet
			}
		}
	}
	return net.JoinHostPort("192.168.1.50", port), "192.168.1.0/24"
}

func envIntOr(k string, def int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func envBoolOr(k string, def bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(k)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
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
