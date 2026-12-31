// Package client provides a TLS 1.3 HTTP client with strict X.509 SHA-256 certificate pinning
// for communicating with keelan-server.
package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	ErrNotFound    = errors.New("not found")
	ErrNotModified = errors.New("not modified")
	ErrConflict    = errors.New("conflict")
)

// VaultMeta mirrors the server's canonical metadata for a single .kdbx database.
type VaultMeta struct {
	ID             string    `json:"id"`
	SHA256         string    `json:"sha256"`
	Size           int64     `json:"size"`
	ModifiedAt     time.Time `json:"modified_at"`
	UpdatedBy      string    `json:"updated_by"`
	ConflictsCount int       `json:"conflicts_count"`
}

// ConflictInfo describes a pending conflict copy stored on keelan-server.
type ConflictInfo struct {
	Name       string    `json:"name"`
	SHA256     string    `json:"sha256"`
	Size       int64     `json:"size"`
	CreatedAt  time.Time `json:"created_at"`
	DeviceName string    `json:"device_name,omitempty"`
}

// ConflictError is returned on HTTP 409 when the client's If-Match SHA-256 is stale.
type ConflictError struct {
	Current VaultMeta
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("conflict: server sha256 is %s", e.Current.SHA256)
}

func (e *ConflictError) Unwrap() error { return ErrConflict }

// Client communicates with keelan-server over TLS 1.3 with SHA-256 certificate pinning.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// New creates a pinned HTTPS client for keelan-server.
func New(host, expectedFingerprint, token string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	expectedFP := strings.ToLower(strings.TrimSpace(expectedFingerprint))

	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		// We intentionally skip system CA verification and enforce strict SHA-256 leaf cert pinning.
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("server presented no certificate")
			}
			sum := sha256.Sum256(rawCerts[0])
			got := hex.EncodeToString(sum[:])
			if got != expectedFP {
				return fmt.Errorf("tls certificate pin mismatch: got %s, expected %s", got, expectedFP)
			}
			return nil
		},
	}

	transport := &http.Transport{
		TLSClientConfig:     tlsCfg,
		ForceAttemptHTTP2:   true,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: 3 * time.Second,
	}

	baseURL := "https://" + strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http: &http.Client{
			Transport: transport,
			Timeout:   timeout,
		},
	}
}

func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return req, nil
}

// Health probes the server (fast LAN check).
// closeQuietly closes an io.Closer while explicitly discarding the error (safe for read-only HTTP bodies/conns).
func closeQuietly(c io.Closer) {
	_ = c.Close()
}

func (c *Client) Health(ctx context.Context) error {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health status %d", resp.StatusCode)
	}
	return nil
}

// ListVaults returns the IDs of all databases available for this user on the server.
func (c *Client) ListVaults(ctx context.Context) ([]string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/vaults", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list vaults status %d", resp.StatusCode)
	}
	var body struct {
		Vaults []VaultMeta `json:"vaults"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(body.Vaults))
	for _, v := range body.Vaults {
		if v.ID != "" {
			out = append(out, v.ID)
		}
	}
	return out, nil
}

// GetMeta fetches metadata for a vault.
func (c *Client) GetMeta(ctx context.Context, vaultID string) (VaultMeta, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/vaults/"+url.PathEscape(vaultID)+"/meta", nil)
	if err != nil {
		return VaultMeta{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return VaultMeta{}, err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode == http.StatusNotFound {
		return VaultMeta{}, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return VaultMeta{}, fmt.Errorf("get meta status %d", resp.StatusCode)
	}
	var meta VaultMeta
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		return VaultMeta{}, err
	}
	return meta, nil
}

// DownloadVault fetches the KDBX bytes. Returns ErrNotModified if ifNoneMatch matches.
func (c *Client) DownloadVault(ctx context.Context, vaultID, ifNoneMatch string) ([]byte, string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/vaults/"+url.PathEscape(vaultID), nil)
	if err != nil {
		return nil, "", err
	}
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", `"`+ifNoneMatch+`"`)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer closeQuietly(resp.Body)
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, "", ErrNotFound
	case http.StatusNotModified:
		return nil, ifNoneMatch, ErrNotModified
	case http.StatusOK:
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, "", err
		}
		sha := strings.Trim(resp.Header.Get("ETag"), `"`)
		if sha == "" {
			sum := sha256.Sum256(data)
			sha = hex.EncodeToString(sum[:])
		}
		return data, sha, nil
	default:
		return nil, "", fmt.Errorf("download status %d", resp.StatusCode)
	}
}

// UploadVault performs a CAS upload with If-Match.
func (c *Client) UploadVault(ctx context.Context, vaultID string, data []byte, ifMatch, deviceName string) (VaultMeta, error) {
	req, err := c.newRequest(ctx, http.MethodPut, "/v1/vaults/"+url.PathEscape(vaultID), bytes.NewReader(data))
	if err != nil {
		return VaultMeta{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	if deviceName != "" {
		req.Header.Set("X-Device-Name", deviceName)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return VaultMeta{}, err
	}
	defer closeQuietly(resp.Body)

	if resp.StatusCode == http.StatusConflict {
		var body struct {
			Current VaultMeta `json:"current"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return VaultMeta{}, &ConflictError{Current: body.Current}
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return VaultMeta{}, fmt.Errorf("upload status %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var meta VaultMeta
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		return VaultMeta{}, err
	}
	return meta, nil
}

func (c *Client) UploadConflict(ctx context.Context, vaultID string, data []byte, deviceName string) (ConflictInfo, error) {
	req, err := c.newRequest(ctx, http.MethodPost, "/v1/vaults/"+url.PathEscape(vaultID)+"/conflicts", bytes.NewReader(data))
	if err != nil {
		return ConflictInfo{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if deviceName != "" {
		req.Header.Set("X-Device-Name", deviceName)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return ConflictInfo{}, err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		return ConflictInfo{}, fmt.Errorf("upload conflict status %d", resp.StatusCode)
	}
	var info ConflictInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return ConflictInfo{}, err
	}
	return info, nil
}

func (c *Client) ListConflicts(ctx context.Context, vaultID string) ([]ConflictInfo, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/vaults/"+url.PathEscape(vaultID)+"/conflicts", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list conflicts status %d", resp.StatusCode)
	}
	var body struct {
		Conflicts []ConflictInfo `json:"conflicts"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	return body.Conflicts, nil
}

func (c *Client) DownloadConflict(ctx context.Context, vaultID, name string) ([]byte, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/vaults/"+url.PathEscape(vaultID)+"/conflicts/"+url.PathEscape(name), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download conflict status %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func (c *Client) DeleteConflict(ctx context.Context, vaultID, name string) error {
	req, err := c.newRequest(ctx, http.MethodDelete, "/v1/vaults/"+url.PathEscape(vaultID)+"/conflicts/"+url.PathEscape(name), nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("delete conflict status %d", resp.StatusCode)
	}
	return nil
}

// ProbeServerFingerprint performs a TLS 1.3 handshake to retrieve the server's leaf certificate SHA-256
// so the user can visually verify the 8-char SAS code before exchanging a short PIN.
func ProbeServerFingerprint(host string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := tls.DialWithDialer(dialer, "tcp", host, &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
	})
	if err != nil {
		return "", err
	}
	defer closeQuietly(conn)
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return "", errors.New("server presented no certificate")
	}
	sum := sha256.Sum256(certs[0].Raw)
	return hex.EncodeToString(sum[:]), nil
}

// PairExchangeResult holds the credentials returned after exchanging a single-use PIN.
type PairExchangeResult struct {
	Token       string `json:"token"`
	Subnet      string `json:"subnet"`
	Fingerprint string `json:"fingerprint"`
}

// ExchangePIN exchanges a short single-use PIN over a certificate-pinned TLS 1.3 connection.
func ExchangePIN(ctx context.Context, host, expectedFingerprint, pin string) (*PairExchangeResult, error) {
	cli := New(host, expectedFingerprint, "", 5*time.Second)
	payload, _ := json.Marshal(map[string]string{"pin": pin})
	req, err := cli.newRequest(ctx, http.MethodPost, "/v1/pair/exchange", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("PIN exchange failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var out PairExchangeResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Register creates a brand-new user account on keelan-server (when Open LAN Registration is enabled)
// over a certificate-pinned TLS 1.3 connection. Existing usernames are rejected with 409 Conflict.
func Register(ctx context.Context, host, expectedFingerprint, username string) (*PairExchangeResult, error) {
	cli := New(host, expectedFingerprint, "", 5*time.Second)
	payload, _ := json.Marshal(map[string]string{"user": strings.TrimSpace(username)})
	req, err := cli.newRequest(ctx, http.MethodPost, "/v1/register", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := cli.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return nil, decodeAPIError(resp)
	}
	var out PairExchangeResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MeInfo holds the authenticated user's identity returned by GET /v1/me.
type MeInfo struct {
	User string `json:"user"`
}

// PairInfo holds a newly generated PIN, compact URI, and QR PNG (base64) for pairing another device.
type PairInfo struct {
	User       string `json:"user"`
	PIN        string `json:"pin"`
	ExpiresAt  string `json:"expires_at"`
	VerifyCode string `json:"verify_code"`
	Host       string `json:"host"`
	PairURI    string `json:"pair_uri"`
	QRPngB64   string `json:"qr_png_b64"`
}

func decodeAPIError(resp *http.Response) error {
	var body struct {
		Error string `json:"error"`
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if json.Unmarshal(raw, &body) == nil && body.Error != "" {
		return errors.New(body.Error)
	}
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
}

// Me returns the authenticated user's identity.
func (c *Client) Me(ctx context.Context) (MeInfo, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/me", nil)
	if err != nil {
		return MeInfo{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return MeInfo{}, err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return MeInfo{}, decodeAPIError(resp)
	}
	var out MeInfo
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return MeInfo{}, err
	}
	return out, nil
}

// PairSelf issues a fresh 5-minute PIN and QR code for the authenticated user's own account.
func (c *Client) PairSelf(ctx context.Context) (PairInfo, error) {
	req, err := c.newRequest(ctx, http.MethodPost, "/v1/me/pair", nil)
	if err != nil {
		return PairInfo{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return PairInfo{}, err
	}
	defer closeQuietly(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return PairInfo{}, decodeAPIError(resp)
	}
	var out PairInfo
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return PairInfo{}, err
	}
	return out, nil
}
