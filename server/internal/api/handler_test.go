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

	"keesync/server/internal/api"
	"keesync/server/internal/store"
	"keesync/server/internal/users"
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
		CertDER:     []byte{0x30, 0x82},
		Fingerprint: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Subnet:      "192.168.0.0/24",
		PinManager:  pm,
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
