package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"keelan/server/internal/api"
	"keelan/server/internal/store"
	"keelan/server/internal/users"
)

func fakeKDBX(payload string) []byte {
	hdr := []byte{0x03, 0xd9, 0xa2, 0x9a, 0x67, 0xfb, 0x4b, 0xb5, 0x04, 0x00, 0x00, 0x00}
	return append(hdr, []byte(payload)...)
}

func setupTestServer(t *testing.T) (*httptest.Server, *users.Manager, *api.PinManager, string, string) {
	t.Helper()
	dir := t.TempDir()
	ms := store.NewMulti(dir, 3)
	um := users.NewManager(filepath.Join(dir, "config"))
	token, err := um.EnsureDefaultUser("francesco", "test-secret-token")
	if err != nil {
		t.Fatalf("EnsureDefaultUser: %v", err)
	}
	pm := api.NewPinManager(filepath.Join(dir, "config"))
	pairCfg := &api.PairConfig{
		Version:       "0.4.0",
		ConfigDir:     filepath.Join(dir, "config"),
		CertDER:       []byte{0x30, 0x82},
		Fingerprint:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		AdvertiseHost: "keelan.lan",
		Subnet:        "192.168.0.0/24",
		PinManager:    pm,
		AllowRegister: true,
		MaxUsers:      10,
	}
	srv := httptest.NewServer(api.NewServer(ms, um, 10, pairCfg))
	t.Cleanup(srv.Close)
	return srv, um, pm, token, dir
}

func doReq(t *testing.T, method, url, token string, body []byte, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do(%s %s): %v", method, url, err)
	}
	return resp
}

func TestHealthAndAuth(t *testing.T) {
	srv, _, _, _, _ := setupTestServer(t)

	resp := doReq(t, http.MethodGet, srv.URL+"/v1/health", "", nil, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on health, got %d", resp.StatusCode)
	}

	resp2 := doReq(t, http.MethodGet, srv.URL+"/v1/vaults", "", nil, nil)
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp2.StatusCode)
	}
}

func TestVaultLifecycleCASAndHistory(t *testing.T) {
	srv, _, _, token, dataDir := setupTestServer(t)

	respBad := doReq(t, http.MethodPut, srv.URL+"/v1/vaults/main", token, []byte("not-a-kdbx-file"), map[string]string{
		"If-Match": "*",
	})
	respBad.Body.Close()
	if respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid KDBX, got %d", respBad.StatusCode)
	}

	v1 := fakeKDBX("version-1")
	resp1 := doReq(t, http.MethodPut, srv.URL+"/v1/vaults/main", token, v1, map[string]string{
		"If-Match":      "*",
		"X-Device-Name": "ubuntu",
	})
	var meta1 store.VaultMeta
	if err := json.NewDecoder(resp1.Body).Decode(&meta1); err != nil {
		t.Fatalf("decode meta1: %v", err)
	}
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on initial put, got %d", resp1.StatusCode)
	}

	resp304 := doReq(t, http.MethodGet, srv.URL+"/v1/vaults/main", token, nil, map[string]string{
		"If-None-Match": `"` + meta1.SHA256 + `"`,
	})
	resp304.Body.Close()
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304, got %d", resp304.StatusCode)
	}

	respConflict := doReq(t, http.MethodPut, srv.URL+"/v1/vaults/main", token, fakeKDBX("stale"), map[string]string{
		"If-Match":      "0000000000000000000000000000000000000000000000000000000000000000",
		"X-Device-Name": "android",
	})
	respConflict.Body.Close()
	if respConflict.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d", respConflict.StatusCode)
	}

	prevHash := meta1.SHA256
	for _, label := range []string{"v2", "v3", "v4", "v5"} {
		resp := doReq(t, http.MethodPut, srv.URL+"/v1/vaults/main", token, fakeKDBX(label), map[string]string{
			"If-Match":      prevHash,
			"X-Device-Name": "macbook",
		})
		var m store.VaultMeta
		_ = json.NewDecoder(resp.Body).Decode(&m)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for %s, got %d", label, resp.StatusCode)
		}
		prevHash = m.SHA256
	}

	histEntries, err := os.ReadDir(filepath.Join(dataDir, "users", "francesco", "history", "main"))
	if err != nil {
		t.Fatalf("readdir history: %v", err)
	}
	if len(histEntries) != 3 {
		t.Fatalf("expected 3 history backups after rotation, got %d", len(histEntries))
	}
}

func TestConcurrentCASOnlyOneWins(t *testing.T) {
	srv, _, _, token, _ := setupTestServer(t)

	resp1 := doReq(t, http.MethodPut, srv.URL+"/v1/vaults/main", token, fakeKDBX("base"), map[string]string{
		"If-Match": "*",
	})
	var base store.VaultMeta
	_ = json.NewDecoder(resp1.Body).Decode(&base)
	resp1.Body.Close()

	const workers = 10
	var wg sync.WaitGroup
	results := make(chan int, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := fakeKDBX("concurrent-writer-" + string(rune('a'+idx)))
			resp := doReq(t, http.MethodPut, srv.URL+"/v1/vaults/main", token, payload, map[string]string{
				"If-Match": base.SHA256,
			})
			resp.Body.Close()
			results <- resp.StatusCode
		}(i)
	}
	wg.Wait()
	close(results)

	okCount := 0
	conflictCount := 0
	for code := range results {
		switch code {
		case http.StatusOK:
			okCount++
		case http.StatusConflict:
			conflictCount++
		default:
			t.Fatalf("unexpected status %d", code)
		}
	}
	if okCount != 1 || conflictCount != workers-1 {
		t.Fatalf("expected 1 OK and %d Conflict, got %d OK and %d Conflict", workers-1, okCount, conflictCount)
	}
}

func TestMultiUserIsolationAndPin(t *testing.T) {
	srv, um, pm, francescoTok, _ := setupTestServer(t)

	// Add second family member while server is already running (hot reload)
	if _, err := um.AddUser("maria"); err != nil {
		t.Fatalf("AddUser maria: %v", err)
	}

	// Issue a short PIN specifically for maria and exchange it
	pin, _, err := pm.GenerateForUser("maria", 5*time.Minute)
	if err != nil {
		t.Fatalf("GenerateForUser: %v", err)
	}
	exBody, _ := json.Marshal(map[string]string{"pin": pin})
	exResp := doReq(t, http.MethodPost, srv.URL+"/v1/pair/exchange", "", exBody, nil)
	var exData struct {
		User  string `json:"user"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(exResp.Body).Decode(&exData)
	exResp.Body.Close()
	if exResp.StatusCode != http.StatusOK || exData.User != "maria" || exData.Token == "" {
		t.Fatalf("PIN exchange failed: status=%d data=%+v", exResp.StatusCode, exData)
	}
	mariaTok := exData.Token

	// Both upload a database named "main" with completely different contents
	fData := fakeKDBX("francesco-private-db")
	mData := fakeKDBX("maria-private-db")
	doReq(t, http.MethodPut, srv.URL+"/v1/vaults/main", francescoTok, fData, map[string]string{"If-Match": "*"}).Body.Close()
	doReq(t, http.MethodPut, srv.URL+"/v1/vaults/work", francescoTok, fakeKDBX("francesco-work"), map[string]string{"If-Match": "*"}).Body.Close()
	doReq(t, http.MethodPut, srv.URL+"/v1/vaults/main", mariaTok, mData, map[string]string{"If-Match": "*"}).Body.Close()

	// Maria's list must show ONLY her own "main" (never francesco's "work")
	mListResp := doReq(t, http.MethodGet, srv.URL+"/v1/vaults", mariaTok, nil, nil)
	var mList struct {
		Vaults []store.VaultMeta `json:"vaults"`
	}
	_ = json.NewDecoder(mListResp.Body).Decode(&mList)
	mListResp.Body.Close()
	if len(mList.Vaults) != 1 || mList.Vaults[0].ID != "main" {
		t.Fatalf("maria should see only her own main db, got %+v", mList.Vaults)
	}

	// Maria cannot read francesco's "work"
	mWorkResp := doReq(t, http.MethodGet, srv.URL+"/v1/vaults/work", mariaTok, nil, nil)
	mWorkResp.Body.Close()
	if mWorkResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when maria accesses francesco's work db, got %d", mWorkResp.StatusCode)
	}

	// Each user downloads their own distinct "main"
	mGet := doReq(t, http.MethodGet, srv.URL+"/v1/vaults/main", mariaTok, nil, nil)
	gotM, _ := io.ReadAll(mGet.Body)
	mGet.Body.Close()
	if !bytes.Equal(gotM, mData) {
		t.Fatalf("maria did not get her own main db bytes")
	}
}

func TestConflictsEndpoints(t *testing.T) {
	srv, _, _, token, _ := setupTestServer(t)

	cData := fakeKDBX("android-offline-edit")
	resp := doReq(t, http.MethodPost, srv.URL+"/v1/vaults/main/conflicts", token, cData, map[string]string{
		"X-Device-Name": "pixel9",
	})
	var info store.ConflictInfo
	_ = json.NewDecoder(resp.Body).Decode(&info)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", resp.StatusCode)
	}

	listResp := doReq(t, http.MethodGet, srv.URL+"/v1/vaults/main/conflicts", token, nil, nil)
	var listBody struct {
		Conflicts []store.ConflictInfo `json:"conflicts"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&listBody)
	listResp.Body.Close()
	if len(listBody.Conflicts) != 1 || listBody.Conflicts[0].Name != info.Name {
		t.Fatalf("expected 1 conflict %s, got %+v", info.Name, listBody.Conflicts)
	}

	delResp := doReq(t, http.MethodDelete, srv.URL+"/v1/vaults/main/conflicts/"+info.Name, token, nil, nil)
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 No Content, got %d", delResp.StatusCode)
	}
}

func TestOpenRegisterConcurrentPinsAndAdminWeb(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "config")
	ms := store.NewMulti(dir, 3)
	um := users.NewManager(cfgDir)
	pm := api.NewPinManager(cfgDir)

	// 1. Without AdminPassword, /admin returns 404
	noAdminSrv := httptest.NewServer(api.NewServer(ms, um, 10, &api.PairConfig{
		ConfigDir:     cfgDir,
		CertDER:       []byte{0x30, 0x82},
		Fingerprint:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PinManager:    pm,
		AllowRegister: true,
		MaxUsers:      10,
	}))
	defer noAdminSrv.Close()
	r404 := doReq(t, http.MethodGet, noAdminSrv.URL+"/admin", "", nil, nil)
	r404.Body.Close()
	if r404.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when KP_ADMIN_PASSWORD is empty, got %d", r404.StatusCode)
	}

	// 2. Server with Open LAN Registration + /admin Web UI enabled
	srv := httptest.NewServer(api.NewServer(ms, um, 10, &api.PairConfig{
		Version:       "0.4.0",
		ConfigDir:     cfgDir,
		CertDER:       []byte{0x30, 0x82},
		Fingerprint:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		AdvertiseHost: "keelan.lan",
		Subnet:        "192.168.0.0/24",
		PinManager:    pm,
		AdminPassword: "super-secret-admin-pass",
		AllowRegister: true,
		MaxUsers:      10,
	}))
	defer srv.Close()

	// 3. New user self-registers via POST /v1/register
	regBody, _ := json.Marshal(map[string]string{"user": "alex"})
	regResp := doReq(t, http.MethodPost, srv.URL+"/v1/register", "", regBody, nil)
	var regData struct {
		User  string `json:"user"`
		Token string `json:"token"`
	}
	_ = json.NewDecoder(regResp.Body).Decode(&regData)
	regResp.Body.Close()
	if regResp.StatusCode != http.StatusCreated || regData.User != "alex" || regData.Token == "" {
		t.Fatalf("register alex failed: status=%d data=%+v", regResp.StatusCode, regData)
	}

	// 4. Re-registering existing user (even different case) MUST fail with 409 Conflict
	dupBody, _ := json.Marshal(map[string]string{"user": "Alex"})
	dupResp := doReq(t, http.MethodPost, srv.URL+"/v1/register", "", dupBody, nil)
	dupResp.Body.Close()
	if dupResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate username Alex, got %d", dupResp.StatusCode)
	}

	// 5. Second user "sara" registers, and both alex & sara generate concurrent self-service PINs
	saraRegBody, _ := json.Marshal(map[string]string{"user": "sara"})
	saraReg := doReq(t, http.MethodPost, srv.URL+"/v1/register", "", saraRegBody, nil)
	var saraData struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(saraReg.Body).Decode(&saraData)
	saraReg.Body.Close()

	alexPairResp := doReq(t, http.MethodPost, srv.URL+"/v1/me/pair", regData.Token, nil, nil)
	var alexPair struct {
		User string `json:"user"`
		PIN  string `json:"pin"`
	}
	_ = json.NewDecoder(alexPairResp.Body).Decode(&alexPair)
	alexPairResp.Body.Close()

	saraPairResp := doReq(t, http.MethodPost, srv.URL+"/v1/me/pair", saraData.Token, nil, nil)
	var saraPair struct {
		User string `json:"user"`
		PIN  string `json:"pin"`
	}
	_ = json.NewDecoder(saraPairResp.Body).Decode(&saraPair)
	saraPairResp.Body.Close()

	if alexPairResp.StatusCode != http.StatusOK || saraPairResp.StatusCode != http.StatusOK {
		t.Fatalf("concurrent /v1/me/pair failed: alex=%d sara=%d", alexPairResp.StatusCode, saraPairResp.StatusCode)
	}

	// Both PINs must remain valid concurrently
	for _, tc := range []struct {
		wantUser string
		pin      string
	}{
		{"alex", alexPair.PIN},
		{"sara", saraPair.PIN},
	} {
		b, _ := json.Marshal(map[string]string{"pin": tc.pin})
		r := doReq(t, http.MethodPost, srv.URL+"/v1/pair/exchange", "", b, nil)
		var out struct {
			User string `json:"user"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		r.Body.Close()
		if r.StatusCode != http.StatusOK || out.User != tc.wantUser {
			t.Fatalf("exchange PIN for %s failed: status=%d got=%q", tc.wantUser, r.StatusCode, out.User)
		}
	}

	// 6. /admin Web UI login, CSRF check, toggle allow_register OFF, and delete user
	admHdr := map[string]string{"X-Requested-With": "keelan-admin"}
	// Missing CSRF header must be 403
	noCsrf := doReq(t, http.MethodPost, srv.URL+"/admin/api/login", "", []byte(`{"password":"super-secret-admin-pass"}`), nil)
	noCsrf.Body.Close()
	if noCsrf.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without X-Requested-With, got %d", noCsrf.StatusCode)
	}

	loginResp := doReq(t, http.MethodPost, srv.URL+"/admin/api/login", "", []byte(`{"password":"super-secret-admin-pass"}`), admHdr)
	cookies := loginResp.Cookies()
	loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK || len(cookies) == 0 {
		t.Fatalf("admin login failed: status=%d cookies=%d", loginResp.StatusCode, len(cookies))
	}
	admHdr["Cookie"] = cookies[0].Name + "=" + cookies[0].Value

	// Turn off open registration via /admin/api/settings
	setResp := doReq(t, http.MethodPost, srv.URL+"/admin/api/settings", "", []byte(`{"allow_register":false}`), admHdr)
	setResp.Body.Close()
	if setResp.StatusCode != http.StatusOK {
		t.Fatalf("admin settings update failed: %d", setResp.StatusCode)
	}

	// New registration must now be rejected with 403
	blockedResp := doReq(t, http.MethodPost, srv.URL+"/v1/register", "", []byte(`{"user":"bob"}`), nil)
	blockedResp.Body.Close()
	if blockedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when registration is disabled, got %d", blockedResp.StatusCode)
	}

	// Admin deletes sara
	delResp := doReq(t, http.MethodDelete, srv.URL+"/admin/api/users/sara", "", nil, admHdr)
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 deleting sara, got %d", delResp.StatusCode)
	}
}
