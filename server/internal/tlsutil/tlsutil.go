package tlsutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ServerTLS holds the loaded TLS certificate and its SHA-256 DER fingerprint.
type ServerTLS struct {
	Certificate    tls.Certificate
	Fingerprint    string // 64-char lowercase hex SHA-256 of leaf DER cert
	FingerprintB64 string // 43-char Base64URL (unpadded) SHA-256 for compact QR
}

// LoadOrGenerateCert loads server.crt/server.key from configDir or generates a new ECDSA P-256 cert
// including SANs for all advertiseHosts, local hostname (.local / .lan), and private LAN IPv4 addresses.
func LoadOrGenerateCert(configDir string, advertiseHosts []string) (*ServerTLS, error) {
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir config dir: %w", err)
	}
	certPath := filepath.Join(configDir, "server.crt")
	keyPath := filepath.Join(configDir, "server.key")

	if _, err := os.Stat(certPath); os.IsNotExist(err) {
		if err := generateSelfSigned(certPath, keyPath, advertiseHosts); err != nil {
			return nil, fmt.Errorf("generate self-signed cert: %w", err)
		}
	}

	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("load keypair: %w", err)
	}
	if len(cert.Certificate) == 0 {
		return nil, fmt.Errorf("empty certificate chain")
	}
	sum := sha256.Sum256(cert.Certificate[0])
	return &ServerTLS{
		Certificate:    cert,
		Fingerprint:    hex.EncodeToString(sum[:]),
		FingerprintB64: base64.RawURLEncoding.EncodeToString(sum[:]),
	}, nil
}

func generateSelfSigned(certPath, keyPath string, advertiseHosts []string) error {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return err
	}

	dnsSet := map[string]struct{}{"localhost": {}}
	ipSet := map[string]net.IP{
		"127.0.0.1": net.ParseIP("127.0.0.1"),
		"::1":       net.ParseIP("::1"),
	}

	addHost := func(raw string) {
		h := strings.TrimSpace(raw)
		if h == "" {
			return
		}
		h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
		if hostOnly, _, err := net.SplitHostPort(h); err == nil {
			h = hostOnly
		}
		h = strings.Trim(h, "[]")
		if h == "" {
			return
		}
		if ip := net.ParseIP(h); ip != nil {
			ipSet[ip.String()] = ip
		} else {
			dnsSet[h] = struct{}{}
			// If a bare hostname is given, also include .local and .lan variants automatically.
			if !strings.Contains(h, ".") {
				dnsSet[h+".local"] = struct{}{}
				dnsSet[h+".lan"] = struct{}{}
			}
		}
	}

	for _, raw := range advertiseHosts {
		addHost(raw)
	}

	// Include OS hostname (+ .local / .lan) and local LAN IPv4 addresses automatically.
	if hn, err := os.Hostname(); err == nil && hn != "" {
		base := strings.Split(hn, ".")[0]
		addHost(hn)
		addHost(base)
	}
	if ifaces, err := net.InterfaceAddrs(); err == nil {
		for _, a := range ifaces {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.To4() != nil && !ipNet.IP.IsLoopback() {
				ip := ipNet.IP.To4()
				ipSet[ip.String()] = ip
			}
		}
	}

	dnsNames := make([]string, 0, len(dnsSet))
	for d := range dnsSet {
		dnsNames = append(dnsNames, d)
	}
	ips := make([]net.IP, 0, len(ipSet))
	for _, ip := range ipSet {
		ips = append(ips, ip)
	}

	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "keesync-server",
			Organization: []string{"KeeSync"},
		},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dnsNames,
		IPAddresses:           ips,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return err
	}

	keyBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})

	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return err
	}
	return nil
}

// LoadOrGenerateToken returns overrideToken if non-empty, otherwise loads or generates a 192-bit Base64URL token.
func LoadOrGenerateToken(configDir, overrideToken string) (string, error) {
	if t := strings.TrimSpace(overrideToken); t != "" {
		return t, nil
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return "", err
	}
	tokenPath := filepath.Join(configDir, "token")
	if b, err := os.ReadFile(tokenPath); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	}
	// 24 bytes = 192 bits of entropy -> 32 chars Base64URL (compact for QR, cryptographically strong)
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0o600); err != nil {
		return "", err
	}
	return token, nil
}
