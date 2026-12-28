package syncer_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"keesync/desktop/internal/client"
	"keesync/desktop/internal/config"
	"keesync/desktop/internal/syncer"
)

func fakeKDBX(tag string) []byte {
	hdr := []byte{0x03, 0xd9, 0xa2, 0x9a, 0x67, 0xfb, 0x4b, 0xb5, 0x04, 0x00, 0x00, 0x00}
	return append(hdr, []byte(tag)...)
}

func makeSelfSignedTLS(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "kp-test"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}, hex.EncodeToString(sum[:])
}

func TestParsePairingURI(t *testing.T) {
	fp := strings.Repeat("a", 64)
	info, err := config.ParsePairingURI("keesync://pair?host=192.168.1.50:8443&fp=" + fp + "&token=secret&subnet=192.168.1.0/24")
	if err != nil {
		t.Fatalf("ParsePairingURI failed: %v", err)
	}
	if info.Host != "192.168.1.50:8443" || info.Fingerprint != fp || info.Token != "secret" || info.Subnet != "192.168.1.0/24" {
		t.Fatalf("unexpected info: %+v", info)
	}
}

func TestPinnedTLSSyncPushAndConflict(t *testing.T) {
	cert, fp := makeSelfSignedTLS(t)

	var currentData []byte
	var currentSHA string
	conflicts := map[string][]byte{}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /v1/vaults/main/meta", func(w http.ResponseWriter, _ *http.Request) {
		if currentData == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(client.VaultMeta{
			ID:             "main",
			SHA256:         currentSHA,
			Size:           int64(len(currentData)),
			ModifiedAt:     time.Now().UTC(),
			UpdatedBy:      "test",
			ConflictsCount: len(conflicts),
		})
	})
	mux.HandleFunc("GET /v1/vaults/main", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("ETag", `"`+currentSHA+`"`)
		_, _ = w.Write(currentData)
	})
	mux.HandleFunc("PUT /v1/vaults/main", func(w http.ResponseWriter, r *http.Request) {
		ifMatch := strings.Trim(r.Header.Get("If-Match"), `"`)
		if currentData != nil && ifMatch != currentSHA {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"current": client.VaultMeta{ID: "main", SHA256: currentSHA},
			})
			return
		}
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		currentData = buf
		sum := sha256.Sum256(buf)
		currentSHA = hex.EncodeToString(sum[:])
		_ = json.NewEncoder(w).Encode(client.VaultMeta{ID: "main", SHA256: currentSHA, Size: int64(len(buf))})
	})
	mux.HandleFunc("POST /v1/vaults/main/conflicts", func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		name := "20261227T190000Z-ubuntu-deadbeef.kdbx"
		conflicts[name] = buf
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(client.ConflictInfo{Name: name})
	})
	mux.HandleFunc("GET /v1/vaults/main/conflicts", func(w http.ResponseWriter, _ *http.Request) {
		list := make([]client.ConflictInfo, 0, len(conflicts))
		for k := range conflicts {
			list = append(list, client.ConflictInfo{Name: k})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"conflicts": list})
	})
	mux.HandleFunc("GET /v1/vaults/main/conflicts/{name}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(conflicts[r.PathValue("name")])
	})

	srv := httptest.NewUnstartedServer(mux)
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	}
	srv.StartTLS()
	defer srv.Close()

	cfgDir := t.TempDir()
	t.Setenv("KP_CONFIG_DIR", cfgDir)

	localFile := filepath.Join(t.TempDir(), "vault.kdbx")
	if err := os.WriteFile(localFile, fakeKDBX("initial"), 0o600); err != nil {
		t.Fatal(err)
	}

	host := strings.TrimPrefix(srv.URL, "https://")
	cfg := &config.Config{
		Host:        host,
		Fingerprint: fp,
		Token:       "tok",
		Databases:   map[string]string{"main": localFile},
		DeviceName:  "ubuntu",
	}

	// Wrong pin must fail health check (offline outcome)
	badCfg := *cfg
	badCfg.Fingerprint = strings.Repeat("0", 64)
	badRes, err := syncer.New(&badCfg).SyncOnce(context.Background())
	if err != nil || badRes.Outcome != syncer.OutcomeOffline {
		t.Fatalf("expected offline on pin mismatch, got %+v err=%v", badRes, err)
	}

	// Initial push succeeds
	s := syncer.New(cfg)
	res1, err := s.SyncOnce(context.Background())
	if err != nil || res1.Outcome != syncer.OutcomePushed {
		t.Fatalf("expected pushed, got %+v err=%v", res1, err)
	}

	// Simulate concurrent edit on both NAS and local
	remoteEdit := fakeKDBX("macbook-edit")
	currentData = remoteEdit
	sum := sha256.Sum256(remoteEdit)
	currentSHA = hex.EncodeToString(sum[:])

	if err := os.WriteFile(localFile, fakeKDBX("ubuntu-offline-edit"), 0o600); err != nil {
		t.Fatal(err)
	}

	res2, err := s.SyncOnce(context.Background())
	if err != nil || res2.Outcome != syncer.OutcomeConflict {
		t.Fatalf("expected conflict, got %+v err=%v", res2, err)
	}
	if len(conflicts) != 1 {
		t.Fatalf("expected 1 conflict uploaded to server, got %d", len(conflicts))
	}
}
