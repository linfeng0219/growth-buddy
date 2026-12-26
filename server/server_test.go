package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func base64Encode(b []byte) string {
	return base64.StdEncoding.EncodeToString(b)
}

func newTestServer(t *testing.T) (*httptest.Server, *Store, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	relDir := filepath.Join(dir, "releases")
	store, err := NewStore(dbPath, relDir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	app := NewAppServer(store, "")
	ts := httptest.NewServer(app)
	t.Cleanup(ts.Close)
	return ts, store, relDir
}

func doJSON(t *testing.T, ts *httptest.Server, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal failed: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, ts.URL+path, rdr)
	if err != nil {
		t.Fatalf("new req failed: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("http %s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func TestUnifiedLoginAndLegacyEndpointsRemoved(t *testing.T) {
	ts, _, _ := newTestServer(t)

	// Health check reports unified protocolVersion
	st, h := doJSON(t, ts, "GET", "/api/health", "", nil)
	if st != 200 || int(h["protocolVersion"].(float64)) != ProtocolVersion {
		t.Fatalf("unexpected protocolVersion in health: %d %+v", st, h)
	}

	// Register family
	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "协议升级测试家",
		"displayName":   "妈妈",
		"username":      "proto_mom",
		"password":      "pass1234",
		"childName":     "小测",
		"childUsername": "proto_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register-family failed: %d %+v", st, reg)
	}
	parentTok := reg["token"].(string)

	// Parent unified login
	st, pLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "proto_mom",
		"password": "pass1234",
	})
	if st != 200 || pLogin["role"] != "parent" || pLogin["token"] == "" {
		t.Fatalf("unified parent login failed: %d %+v", st, pLogin)
	}

	// Child unified login
	st, cLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "proto_kid",
		"password": "kid1234",
	})
	if st != 200 || cLogin["role"] != "child" || cLogin["token"] == "" {
		t.Fatalf("unified child login failed: %d %+v", st, cLogin)
	}
	childTok := cLogin["token"].(string)

	// Legacy endpoints are completely removed (404)
	for _, tc := range []struct {
		method string
		path   string
		tok    string
	}{
		{"POST", "/api/auth/parent-login", ""},
		{"POST", "/api/auth/child-login", ""},
		{"GET", "/api/family/roster?code=123456", ""},
		{"POST", "/api/parent/questions", parentTok},
		{"POST", "/api/parent/import-backup", parentTok},
	} {
		code, _ := doJSON(t, ts, tc.method, tc.path, tc.tok, map[string]any{})
		if code != 404 {
			t.Fatalf("expected legacy endpoint %s %s removed (404), got %d", tc.method, tc.path, code)
		}
	}

	// Parent token cannot call /api/child/* directly anymore
	st, _ = doJSON(t, ts, "GET", "/api/child/state", parentTok, nil)
	if st != 403 {
		t.Fatalf("expected 403 for parent on /api/child/state, got %d", st)
	}
	_ = childTok
}

func TestOTAForceUpdateFloor(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, aLogin := doJSON(t, ts, "POST", "/api/auth/admin-login", "", map[string]any{
		"username": "admin", "password": "admin1234",
	})
	if st != 200 {
		t.Fatalf("admin login failed: %d", st)
	}
	adminTok := aLogin["token"].(string)

	// Mandatory baseline v100
	st, _ = doJSON(t, ts, "POST", "/api/admin/releases", adminTok, map[string]any{
		"versionCode":  100,
		"versionName":  "2026.11.23-1800",
		"releaseNotes": "统一协议强制升级基准版",
		"forceUpdate":  true,
		"downloadUrl":  "https://example.com/v100.apk",
	})
	if st != 201 {
		t.Fatalf("create rel v100 failed: %d", st)
	}

	// Subsequent optional patch v120
	st, _ = doJSON(t, ts, "POST", "/api/admin/releases", adminTok, map[string]any{
		"versionCode":  120,
		"versionName":  "2026.11.23-1810",
		"releaseNotes": "小修小补",
		"forceUpdate":  false,
		"downloadUrl":  "https://example.com/v120.apk",
	})
	if st != 201 {
		t.Fatalf("create rel v120 failed: %d", st)
	}

	// Client v90 (< minForced=100) must still be forced to update to v120
	st, v90 := doJSON(t, ts, "GET", "/api/app/version?platform=android&currentVersionCode=90", "", nil)
	if st != 200 || v90["hasUpdate"] != true || v90["forceUpdate"] != true || int(v90["minSupportedVersionCode"].(float64)) != 100 {
		t.Fatalf("expected v90 forced update: %d %+v", st, v90)
	}

	// Client v105 (>= minForced=100, < 120) gets optional update
	st, v105 := doJSON(t, ts, "GET", "/api/app/version?platform=android&currentVersionCode=105", "", nil)
	if st != 200 || v105["hasUpdate"] != true || v105["forceUpdate"] != false {
		t.Fatalf("expected v105 optional update: %d %+v", st, v105)
	}
}

func TestFullThreePortalAndNativeFlows(t *testing.T) {
	ts, _, _ := newTestServer(t)

	// Health & embedded static pages
	st, h := doJSON(t, ts, "GET", "/api/health", "", nil)
	if st != 200 || h["engine"] != "go-sqlite" || h["version"] != SystemVersion {
		t.Fatalf("unexpected health: %d %+v", st, h)
	}
	resp, err := http.Get(ts.URL + "/admin.html")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("embedded admin.html failed: %v", err)
	}
	_ = resp.Body.Close()

	specJSONResp, err := http.Get(ts.URL + "/shared/pet-spec.json")
	if err != nil || specJSONResp.StatusCode != 200 {
		t.Fatalf("embedded pet-spec.json failed: %v", err)
	}
	_ = specJSONResp.Body.Close()

	specJSResp, err := http.Get(ts.URL + "/shared/pet-spec.js")
	if err != nil || specJSResp.StatusCode != 200 {
		t.Fatalf("embedded pet-spec.js failed: %v", err)
	}
	specJSBody, _ := io.ReadAll(specJSResp.Body)
	_ = specJSResp.Body.Close()
	if !strings.Contains(string(specJSBody), "window.__GB_PET_SPEC") {
		t.Fatalf("pet-spec.js missing __GB_PET_SPEC wrapper")
	}

	// Register family with first child username/password
	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "林家小院",
		"displayName":   "妈妈",
		"username":      "linmama",
		"password":      "pass1234",
		"childName":     "大宝",
		"childUsername": "dabao01",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register-family failed: %d %+v", st, reg)
	}
	parentTok := reg["token"].(string)
	firstChildID := reg["firstChildId"].(string)
	famID := reg["family"].(map[string]any)["id"].(string)

	// Child direct login via unified /api/auth/login
	st, cLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "dabao01",
		"password": "kid1234",
	})
	if st != 200 || cLogin["role"] != "child" || cLogin["childId"] != firstChildID {
		t.Fatalf("child unified login failed: %d %+v", st, cLogin)
	}
	childTok := cLogin["token"].(string)

	// Child cannot access parent or admin APIs
	st, _ = doJSON(t, ts, "GET", "/api/parent/overview", childTok, nil)
	if st != 403 {
		t.Fatalf("expected 403 for child on parent overview, got %d", st)
	}
	st, _ = doJSON(t, ts, "GET", "/api/admin/overview", childTok, nil)
	if st != 403 {
		t.Fatalf("expected 403 for child on admin overview, got %d", st)
	}

	// Parent creates a rope_jump task
	st, taskRes := doJSON(t, ts, "POST", "/api/parent/tasks", parentTok, map[string]any{
		"label":        "一分钟跳绳",
		"pts":          6,
		"scope":        "selected",
		"task_type":    "rope_jump",
		"duration_sec": 60,
		"target_count": 80,
		"childIds":     []string{firstChildID},
	})
	if st != 201 {
		t.Fatalf("create rope task failed: %d %+v", st, taskRes)
	}
	ropeTaskID := taskRes["id"].(string)

	// Rope jump below target should fail
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", childTok, map[string]any{
		"taskId":         ropeTaskID,
		"date":           "2026-11-18",
		"actualCount":    50,
		"actualDuration": 60,
	})
	if st != 400 {
		t.Fatalf("expected 400 for insufficient rope count, got %d", st)
	}

	// Rope jump meeting target should succeed & include pts top-level and optional photoData
	samplePhotoBytes := []byte("\xff\xd8\xff\xe0\x00\x10JFIF-FAKE-JPEG-PHOTO-PAYLOAD")
	samplePhotoData := "data:image/jpeg;base64," + base64Encode(samplePhotoBytes)
	st, chk := doJSON(t, ts, "POST", "/api/child/checkin", childTok, map[string]any{
		"taskId":         ropeTaskID,
		"date":           "2026-11-18",
		"actualCount":    95,
		"actualDuration": 58,
		"photoData":      samplePhotoData,
	})
	if st != 200 || int(chk["pts"].(float64)) != 6 || int(chk["newXp"].(float64)) != 6 || chk["hasPhoto"] != true {
		t.Fatalf("rope checkin with photo failed: %d %+v", st, chk)
	}
	photoURL, _ := chk["photoUrl"].(string)
	if !strings.HasPrefix(photoURL, "/api/checkin-photo/") {
		t.Fatalf("expected photoUrl in checkin response, got: %+v", chk)
	}
	photoResp, err := http.Get(ts.URL + photoURL)
	if err != nil || photoResp.StatusCode != 200 {
		t.Fatalf("fetch checkin photo failed: %v", err)
	}
	gotPhotoBytes, _ := io.ReadAll(photoResp.Body)
	_ = photoResp.Body.Close()
	if !bytes.Equal(gotPhotoBytes, samplePhotoBytes) || photoResp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("checkin photo content mismatch: ct=%s len=%d", photoResp.Header.Get("Content-Type"), len(gotPhotoBytes))
	}

	// Verify parent overview includes recent_logs with has_photo and photo_url
	st, pOv := doJSON(t, ts, "GET", "/api/parent/overview?date=2026-11-18", parentTok, nil)
	if st != 200 {
		t.Fatalf("parent overview failed: %d", st)
	}
	pKids := pOv["children"].([]any)
	pLogs := pKids[0].(map[string]any)["recent_logs"].([]any)
	if len(pLogs) == 0 || pLogs[0].(map[string]any)["has_photo"] != true || pLogs[0].(map[string]any)["photo_url"] != photoURL {
		t.Fatalf("parent overview missing photo info in recent_logs: %+v", pLogs)
	}

	// Native Android convenience routes: choose-starter, mute, pet-name, grant egg, adopt (1 per species, independent pet_name per pet), companion, polaroid
	st, starterRes := doJSON(t, ts, "POST", "/api/child/starter-pet", childTok, map[string]any{"speciesId": "b1", "date": "2026-11-18"})
	if st != 200 || starterRes["adopted_pet"] == nil {
		t.Fatalf("starter-pet failed: %d %+v", st, starterRes)
	}
	st, _ = doJSON(t, ts, "PATCH", "/api/child/mute", childTok, map[string]any{"muted": true})
	if st != 200 {
		t.Fatalf("mute failed: %d", st)
	}
	st, _ = doJSON(t, ts, "PATCH", "/api/child/pet-name", childTok, map[string]any{"petName": "糯米团"})
	if st != 200 {
		t.Fatalf("pet-name failed: %d", st)
	}
	st, _ = doJSON(t, ts, "POST", "/api/parent/grant-egg", parentTok, map[string]any{"childId": firstChildID, "amount": 2})
	if st != 200 {
		t.Fatalf("grant-egg failed: %d", st)
	}
	// While starter pet b1 is still immature (< 200 XP), even with granted egg coupons, adopting a new egg must be rejected
	st, immatureRes := doJSON(t, ts, "POST", "/api/child/adopt", childTok, map[string]any{"speciesId": "b2", "date": "2026-11-18"})
	if st != 400 || !strings.Contains(fmt.Sprintf("%v", immatureRes["error"]), "还未成熟") {
		t.Fatalf("expected 400 immature rejection before pet matures, got %d %+v", st, immatureRes)
	}
	// Mature b1 to >= 200 XP (5 tasks x 50 pts so even if date gap triggers sick heal -20 XP, pet1 still reaches 200+)
	for i := 0; i < 5; i++ {
		stT, tRes := doJSON(t, ts, "POST", "/api/parent/tasks", parentTok, map[string]any{
			"label": fmt.Sprintf("成长任务_%d", i+1),
			"pts":   50,
			"scope": "all",
		})
		if stT != 201 {
			t.Fatalf("create growth task %d failed: %d %+v", i+1, stT, tRes)
		}
		stC, cRes := doJSON(t, ts, "POST", "/api/child/checkin", childTok, map[string]any{
			"taskId": tRes["id"].(string),
			"date":   "2026-11-18",
		})
		if stC != 200 {
			t.Fatalf("checkin growth task %d failed: %d %+v", i+1, stC, cRes)
		}
	}
	st, adoptRes := doJSON(t, ts, "POST", "/api/child/adopt", childTok, map[string]any{"speciesId": "b2", "date": "2026-11-18"})
	if st != 200 {
		t.Fatalf("adopt failed after pet1 matured: %d %+v", st, adoptRes)
	}
	// Adopting another egg (even a different species with remaining coupon) must be rejected while b2 is immature
	st, immature2Res := doJSON(t, ts, "POST", "/api/child/adopt", childTok, map[string]any{"speciesId": "b3", "date": "2026-11-18"})
	if st != 400 || !strings.Contains(fmt.Sprintf("%v", immature2Res["error"]), "还未成熟") {
		t.Fatalf("expected 400 immature rejection while b2 is egg, got %d %+v", st, immature2Res)
	}
	adoptedPet := adoptRes["adopted_pet"].(map[string]any)
	adoptedPetID := adoptedPet["id"].(string)
	st, compRes := doJSON(t, ts, "POST", "/api/child/companion", childTok, map[string]any{"petId": adoptedPetID, "speciesId": "b2"})
	if st != 200 || compRes["state"] == nil {
		t.Fatalf("companion failed: %d %+v", st, compRes)
	}
	st, _ = doJSON(t, ts, "PATCH", "/api/child/pet-name", childTok, map[string]any{"petId": adoptedPetID, "petName": "冰冰团"})
	if st != 200 {
		t.Fatalf("pet-name by petId failed: %d", st)
	}
	st, _ = doJSON(t, ts, "POST", "/api/child/polaroid", childTok, map[string]any{"avatarIdx": 1, "note": "开心打卡", "date": "2026-11-18"})
	if st != 200 {
		t.Fatalf("polaroid failed: %d", st)
	}

	// Verify state persisted correctly and starter pet kept its own independent name
	st, cState := doJSON(t, ts, "GET", "/api/child/state?date=2026-11-18", childTok, nil)
	if st != 200 {
		t.Fatalf("child state failed: %d", st)
	}
	childObj := cState["child"].(map[string]any)
	if childObj["pet_name"] != "冰冰团" || childObj["muted"] != true || childObj["active_companion"] != "b2" || childObj["active_pet_id"] != adoptedPetID {
		t.Fatalf("unexpected child state: %+v", childObj)
	}
	petsList := cState["pets"].([]any)
	if len(petsList) != 2 {
		t.Fatalf("expected 2 pets in 1:N child_pets list, got %d", len(petsList))
	}
	firstPet := petsList[0].(map[string]any)
	if firstPet["pet_name"] != "糯米团" {
		t.Fatalf("expected starter pet to keep independent name 糯米团, got %+v", firstPet)
	}

	// Admin login & CRUD
	st, aLogin := doJSON(t, ts, "POST", "/api/auth/admin-login", "", map[string]any{
		"username": "admin",
		"password": "admin1234",
	})
	if st != 200 {
		t.Fatalf("admin login failed: %d %+v", st, aLogin)
	}
	adminTok := aLogin["token"].(string)

	st, ov := doJSON(t, ts, "GET", "/api/admin/overview?date=2026-11-18", adminTok, nil)
	if st != 200 {
		t.Fatalf("admin overview failed: %d", st)
	}
	stats := ov["stats"].(map[string]any)
	if int(stats["family_count"].(float64)) != 1 || int(stats["today_checkins"].(float64)) != 6 {
		t.Fatalf("unexpected admin stats: %+v", stats)
	}

	// Admin updates family name
	st, _ = doJSON(t, ts, "PATCH", "/api/admin/families/"+famID, adminTok, map[string]any{"name": "林家大院"})
	if st != 200 {
		t.Fatalf("admin update family failed: %d", st)
	}
}

func TestAvatarUploadBuiltinAndPolaroidSnapshot(t *testing.T) {
	ts, _, _ := newTestServer(t)

	// Register family
	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "测试之家",
		"displayName":   "爸爸",
		"username":      "testbaba",
		"password":      "pass1234",
		"childName":     "二宝",
		"childUsername": "erbao01",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register-family failed: %d %+v", st, reg)
	}
	parentTok := reg["token"].(string)
	parentID := reg["parent"].(map[string]any)["id"].(string)
	childID := reg["firstChildId"].(string)

	// Child logs in via unified /api/auth/login
	st, cLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "erbao01",
		"password": "kid1234",
	})
	if st != 200 || cLogin["role"] != "child" {
		t.Fatalf("child unified login failed: %d", st)
	}
	childTok := cLogin["token"].(string)

	// 1. Parent picks built-in avatar index 8 (up to 11 allowed)
	st, pAv1 := doJSON(t, ts, "POST", "/api/parent/avatar", parentTok, map[string]any{"avatarIdx": 8})
	if st != 200 || int(pAv1["parent"].(map[string]any)["avatar_idx"].(float64)) != 8 {
		t.Fatalf("parent built-in avatar failed: %d %+v", st, pAv1)
	}

	// 2. Parent uploads custom JPEG avatar
	parentImgBytes := []byte("\xff\xd8\xff\xe0\x00\x10JFIF-PARENT-AVATAR")
	st, pAv2 := doJSON(t, ts, "POST", "/api/parent/avatar", parentTok, map[string]any{
		"avatarData": "data:image/jpeg;base64," + base64Encode(parentImgBytes),
	})
	if st != 200 {
		t.Fatalf("parent upload avatar failed: %d %+v", st, pAv2)
	}
	pURL, _ := pAv2["parent"].(map[string]any)["avatar_url"].(string)
	if !strings.HasPrefix(pURL, "/api/avatar/parent/"+parentID) {
		t.Fatalf("expected parent avatar_url prefix, got %q", pURL)
	}
	resp, err := http.Get(ts.URL + pURL)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET parent avatar failed: %v", err)
	}
	gotP, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !bytes.Equal(gotP, parentImgBytes) {
		t.Fatalf("parent avatar bytes mismatch")
	}

	// 3. Child selects built-in avatar 10, takes polaroid (server must use child's avatarIdx=10, ignoring body avatarIdx=2)
	st, cAv1 := doJSON(t, ts, "POST", "/api/child/avatar", childTok, map[string]any{"avatarIdx": 10})
	if st != 200 {
		t.Fatalf("child built-in avatar failed: %d %+v", st, cAv1)
	}
	st, pol1 := doJSON(t, ts, "POST", "/api/child/polaroid", childTok, map[string]any{
		"avatarIdx": 2,
		"note":      "内置头像合影",
		"date":      "2026-11-18",
	})
	if st != 200 {
		t.Fatalf("polaroid 1 failed: %d %+v", st, pol1)
	}
	pols1 := pol1["state"].(map[string]any)["polaroids"].([]any)
	if int(pols1[0].(map[string]any)["avatar_idx"].(float64)) != 10 {
		t.Fatalf("expected polaroid to use child's avatar_idx=10, got %+v", pols1[0])
	}

	// 4. Child uploads custom PNG avatar, takes polaroid -> polaroid snapshots custom image via /api/avatar/polaroid/{id}
	childImgBytes := []byte("\x89PNG\r\n\x1a\nFAKE-CHILD-PNG")
	st, cAv2 := doJSON(t, ts, "POST", "/api/child/avatar", childTok, map[string]any{
		"avatarData": "data:image/png;base64," + base64Encode(childImgBytes),
	})
	if st != 200 {
		t.Fatalf("child upload avatar failed: %d %+v", st, cAv2)
	}
	cURL, _ := cAv2["state"].(map[string]any)["child"].(map[string]any)["avatar_url"].(string)
	if !strings.HasPrefix(cURL, "/api/avatar/child/"+childID) {
		t.Fatalf("expected child avatar_url, got %q", cURL)
	}
	st, pol2 := doJSON(t, ts, "POST", "/api/child/polaroid", childTok, map[string]any{
		"note": "自定义头像合影",
		"date": "2026-11-19",
	})
	if st != 200 {
		t.Fatalf("polaroid 2 failed: %d %+v", st, pol2)
	}
	pols2 := pol2["state"].(map[string]any)["polaroids"].([]any)
	polURL, _ := pols2[0].(map[string]any)["avatar_url"].(string)
	if !strings.HasPrefix(polURL, "/api/avatar/polaroid/") {
		t.Fatalf("expected polaroid avatar_url, got %+v", pols2[0])
	}
	polResp, err := http.Get(ts.URL + polURL)
	if err != nil || polResp.StatusCode != 200 {
		t.Fatalf("GET polaroid avatar failed: %v", err)
	}
	gotPol, _ := io.ReadAll(polResp.Body)
	_ = polResp.Body.Close()
	if !bytes.Equal(gotPol, childImgBytes) || polResp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("polaroid avatar bytes/ct mismatch: ct=%s", polResp.Header.Get("Content-Type"))
	}

	// 5. If child switches back to built-in avatar 3, previously taken polaroid keeps its snapshot!
	st, cAv3 := doJSON(t, ts, "POST", "/api/child/avatar", childTok, map[string]any{"avatarIdx": 3})
	if st != 200 {
		t.Fatalf("child revert avatar failed: %d", st)
	}
	child3 := cAv3["state"].(map[string]any)["child"].(map[string]any)
	if int(child3["avatar_idx"].(float64)) != 3 || child3["avatar_url"].(string) != "" {
		t.Fatalf("expected child reverted to idx 3 with empty url, got %+v", child3)
	}
	pols3 := cAv3["state"].(map[string]any)["polaroids"].([]any)
	if pols3[0].(map[string]any)["avatar_url"].(string) != polURL {
		t.Fatalf("expected previous polaroid snapshot to remain intact, got %+v", pols3[0])
	}
}

func TestAppOTAReleaseLifecycle(t *testing.T) {
	ts, _, relDir := newTestServer(t)

	// No release yet
	st, v0 := doJSON(t, ts, "GET", "/api/app/version?platform=android&currentVersionCode=2", "", nil)
	if st != 200 || v0["hasRelease"] != false || v0["hasUpdate"] != false {
		t.Fatalf("expected no release yet: %d %+v", st, v0)
	}

	// Admin login
	st, aLogin := doJSON(t, ts, "POST", "/api/auth/admin-login", "", map[string]any{
		"username": "admin",
		"password": "admin1234",
	})
	if st != 200 {
		t.Fatalf("admin login failed: %d", st)
	}
	adminTok := aLogin["token"].(string)

	// Upload a mock APK via multipart/form-data
	fakeAPK := []byte("PK\x03\x04FAKE-ANDROID-APK-PAYLOAD-FOR-OTA-TEST-v2.1.0")
	expectedHash := sha256.Sum256(fakeAPK)
	expectedSHA := hex.EncodeToString(expectedHash[:])

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("versionCode", "3")
	_ = mw.WriteField("versionName", "2.1.0")
	_ = mw.WriteField("releaseNotes", "新增远程在线升级与 Go 后端")
	_ = mw.WriteField("forceUpdate", "true")
	fw, _ := mw.CreateFormFile("apk", "GrowthBuddyChild-2.1.0.apk")
	_, _ = fw.Write(fakeAPK)
	_ = mw.Close()

	req, _ := http.NewRequest("POST", ts.URL+"/api/admin/releases", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+adminTok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload release failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 201 on release upload, got %d: %s", resp.StatusCode, string(b))
	}
	var created map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&created)
	relID := created["id"].(string)
	if created["sha256"] != expectedSHA || int(created["file_size"].(float64)) != len(fakeAPK) {
		t.Fatalf("unexpected release metadata: %+v", created)
	}

	// Client on versionCode=2 sees update + forceUpdate
	st, v1 := doJSON(t, ts, "GET", "/api/app/version?platform=android&currentVersionCode=2", "", nil)
	if st != 200 || v1["hasUpdate"] != true || v1["forceUpdate"] != true {
		t.Fatalf("expected hasUpdate=true, forceUpdate=true: %d %+v", st, v1)
	}

	// Client already on versionCode=3 sees no update
	st, v2 := doJSON(t, ts, "GET", "/api/app/version?platform=android&currentVersionCode=3", "", nil)
	if st != 200 || v2["hasUpdate"] != false || v2["forceUpdate"] != false {
		t.Fatalf("expected hasUpdate=false for current version: %d %+v", st, v2)
	}

	// Download via /api/app/download/{id} and /api/app/latest.apk
	for _, dlPath := range []string{"/api/app/download/" + relID, "/api/app/latest.apk"} {
		dlResp, err := http.Get(ts.URL + dlPath)
		if err != nil || dlResp.StatusCode != 200 {
			t.Fatalf("download %s failed: %v", dlPath, err)
		}
		ct := dlResp.Header.Get("Content-Type")
		bodyBytes, _ := io.ReadAll(dlResp.Body)
		_ = dlResp.Body.Close()
		if !strings.Contains(ct, "application/vnd.android.package-archive") {
			t.Fatalf("unexpected content-type on %s: %s", dlPath, ct)
		}
		if !bytes.Equal(bodyBytes, fakeAPK) {
			t.Fatalf("downloaded APK bytes mismatch on %s", dlPath)
		}
	}

	// Admin deletes release -> DB record and file removed
	st, _ = doJSON(t, ts, "DELETE", "/api/admin/releases/"+relID, adminTok, nil)
	if st != 200 {
		t.Fatalf("delete release failed: %d", st)
	}
	if _, err := os.Stat(filepath.Join(relDir, relID+".apk")); !os.IsNotExist(err) {
		t.Fatalf("expected local APK file to be deleted")
	}

	// Blank releaseNotes auto-fills from changelog.json matching version date
	st, autoRel := doJSON(t, ts, "POST", "/api/admin/releases", adminTok, map[string]any{
		"versionName":  "2026.11.24-1115",
		"releaseNotes": "",
		"forceUpdate":  false,
		"downloadUrl":  "https://example.com/auto.apk",
	})
	if st != 201 {
		t.Fatalf("auto release notes create failed: %d %+v", st, autoRel)
	}
	notes, _ := autoRel["release_notes"].(string)
	if !strings.Contains(notes, "好友") || !strings.Contains(notes, "• ") || strings.Contains(notes, "732 题") {
		t.Fatalf("expected auto-filled App-only release_notes from 2026-11-24 changelog, got %q", notes)
	}

	// Fish Windows .exe release upload, /api/app/version?platform=fish, /api/app/latest.exe, delete
	fakeEXE := []byte("MZ-fake-fish-exe-payload-67890")
	exeSum := sha256.Sum256(fakeEXE)
	expectedExeSHA := hex.EncodeToString(exeSum[:])

	var fishBuf bytes.Buffer
	fmw := multipart.NewWriter(&fishBuf)
	_ = fmw.WriteField("platform", "fish")
	_ = fmw.WriteField("versionCode", "20")
	_ = fmw.WriteField("versionName", "2026.11.24-1620")
	_ = fmw.WriteField("releaseNotes", "桌面端 fish 首个 OTA 版本")
	_ = fmw.WriteField("forceUpdate", "true")
	fPart, _ := fmw.CreateFormFile("file", "fish-2026.11.24-1620.exe")
	_, _ = fPart.Write(fakeEXE)
	_ = fmw.Close()

	fReq, _ := http.NewRequest("POST", ts.URL+"/api/admin/releases", &fishBuf)
	fReq.Header.Set("Authorization", "Bearer "+adminTok)
	fReq.Header.Set("Content-Type", fmw.FormDataContentType())
	fResp, err := http.DefaultClient.Do(fReq)
	if err != nil {
		t.Fatalf("fish release upload failed: %v", err)
	}
	defer fResp.Body.Close()
	if fResp.StatusCode != 201 {
		b, _ := io.ReadAll(fResp.Body)
		t.Fatalf("expected 201 on fish release upload, got %d: %s", fResp.StatusCode, string(b))
	}
	var fishCreated map[string]any
	_ = json.NewDecoder(fResp.Body).Decode(&fishCreated)
	fishID := fishCreated["id"].(string)
	if fishCreated["platform"] != "fish" || fishCreated["sha256"] != expectedExeSHA {
		t.Fatalf("unexpected fish release metadata: %+v", fishCreated)
	}

	st, fv1 := doJSON(t, ts, "GET", "/api/app/version?platform=fish&currentVersionCode=10", "", nil)
	if st != 200 || fv1["hasUpdate"] != true || fv1["forceUpdate"] != true {
		t.Fatalf("expected fish hasUpdate=true: %d %+v", st, fv1)
	}
	st, fv2 := doJSON(t, ts, "GET", "/api/app/version?platform=fish&currentVersionCode=20", "", nil)
	if st != 200 || fv2["hasUpdate"] != false {
		t.Fatalf("expected fish hasUpdate=false at 20: %d %+v", st, fv2)
	}

	for _, dlPath := range []string{"/api/app/download/" + fishID + ".exe", "/api/app/latest.exe"} {
		dlResp, err := http.Get(ts.URL + dlPath)
		if err != nil || dlResp.StatusCode != 200 {
			t.Fatalf("fish download %s failed: %v", dlPath, err)
		}
		bodyBytes, _ := io.ReadAll(dlResp.Body)
		_ = dlResp.Body.Close()
		if !bytes.Equal(bodyBytes, fakeEXE) {
			t.Fatalf("downloaded EXE bytes mismatch on %s", dlPath)
		}
	}

	st, _ = doJSON(t, ts, "DELETE", "/api/admin/releases/"+fishID, adminTok, nil)
	if st != 200 {
		t.Fatalf("delete fish release failed: %d", st)
	}
	if _, err := os.Stat(filepath.Join(relDir, fishID+".exe")); !os.IsNotExist(err) {
		t.Fatalf("expected local EXE file to be deleted")
	}
}

func TestChangelogLatestDate(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, res := doJSON(t, ts, "GET", "/api/changelog", "", nil)
	if st != 200 {
		t.Fatalf("changelog endpoint failed: %d", st)
	}
	arr, ok := res["changelog"].([]any)
	if !ok || len(arr) < 2 {
		t.Fatalf("expected at least 2 changelog entries, got %+v", res["changelog"])
	}
	first, ok := arr[0].(map[string]any)
	if !ok || first["date"] != "2026-12-08" {
		t.Fatalf("expected newest changelog entry date 2026-12-08, got %+v", arr[0])
	}
	if _, hasSrv := first["server_items"].([]any); !hasSrv {
		t.Fatalf("expected server_items in latest changelog entry: %+v", first)
	}
	hasAppEntry := false
	hasFishEntry := false
	for _, rawEntry := range arr {
		if m, ok := rawEntry.(map[string]any); ok {
			if items, ok2 := m["app_items"].([]any); ok2 && len(items) > 0 {
				hasAppEntry = true
			}
			if _, ok2 := m["fish_items"].([]any); ok2 {
				hasFishEntry = true
			}
		}
	}
	if !hasAppEntry {
		t.Fatalf("expected app_items in changelog entries: %+v", arr)
	}
	if !hasFishEntry {
		t.Fatalf("expected fish_items in changelog entries: %+v", arr)
	}
	latestNotes, _ := res["latest_notes"].(map[string]any)
	if latestNotes == nil || latestNotes["android"] == "" || latestNotes["fish"] == "" {
		t.Fatalf("expected unified latest_notes for android & fish, got %+v", res["latest_notes"])
	}

	// Verify fish blank releaseNotes also auto-fills from changelog.json fish_items
	st, aLogin := doJSON(t, ts, "POST", "/api/auth/admin-login", "", map[string]any{
		"username": "admin", "password": "admin1234",
	})
	if st != 200 {
		t.Fatalf("admin login failed: %d", st)
	}
	adminTok := aLogin["token"].(string)
	st, fishAuto := doJSON(t, ts, "POST", "/api/admin/releases", adminTok, map[string]any{
		"platform":     "fish",
		"versionName":  "2026.11.25-1537",
		"releaseNotes": "",
		"forceUpdate":  false,
		"downloadUrl":  "https://example.com/fish-auto.exe",
	})
	if st != 201 {
		t.Fatalf("auto fish release notes create failed: %d %+v", st, fishAuto)
	}
	fNotes, _ := fishAuto["release_notes"].(string)
	if !strings.Contains(fNotes, "清屏") || !strings.Contains(fNotes, "• ") {
		t.Fatalf("expected fish release_notes auto-filled from changelog.json, got %q", fNotes)
	}
}

func TestAdventureWinDailyCap(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "测试家", "displayName": "妈妈", "username": "momadv", "password": "pass1234",
		"childName": "大宝", "childUsername": "kid_adv", "childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	st, login := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "kid_adv", "password": "pass1234",
	})
	if st != 200 || login["role"] != "child" {
		t.Fatalf("child unified login failed: %d %+v", st, login)
	}
	tok, _ := login["token"].(string)

	for i := 1; i <= 10; i++ {
		st, res := doJSON(t, ts, "POST", "/api/child/adventure-win", tok, map[string]any{"date": "2026-11-23"})
		if st != 200 || int(res["earned_xp"].(float64)) != 1 || int(res["today_adventure_xp"].(float64)) != i {
			t.Fatalf("win %d failed: %d %+v", i, st, res)
		}
	}
	st, capped := doJSON(t, ts, "POST", "/api/child/adventure-win", tok, map[string]any{"date": "2026-11-23"})
	if st != 200 || int(capped["earned_xp"].(float64)) != 0 || capped["reached_limit"] != true || int(capped["new_xp"].(float64)) != 10 {
		t.Fatalf("expected daily cap at 10: %d %+v", st, capped)
	}

	// Next day resets daily cap
	st, nextDay := doJSON(t, ts, "POST", "/api/child/adventure-win", tok, map[string]any{"date": "2026-11-24"})
	if st != 200 || int(nextDay["earned_xp"].(float64)) != 1 || int(nextDay["today_adventure_xp"].(float64)) != 1 || int(nextDay["new_xp"].(float64)) != 11 {
		t.Fatalf("expected next day reset: %d %+v", st, nextDay)
	}
}

func TestParentCoManagement(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "家长协作之家", "displayName": "妈妈", "username": "coop_mom", "password": "pass1234",
		"childName": "大宝", "childUsername": "coop_kid", "childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)
	momID := reg["parent"].(map[string]any)["id"].(string)

	// Add co-parent
	st, coCreated := doJSON(t, ts, "POST", "/api/parent/parents", momTok, map[string]any{
		"username": "coop_dad", "displayName": "爸爸", "password": "dad1234", "avatar_idx": 8,
	})
	if st != 201 {
		t.Fatalf("add co-parent failed: %d %+v", st, coCreated)
	}
	dadID := coCreated["id"].(string)

	// Overview returns both parents
	st, ov := doJSON(t, ts, "GET", "/api/parent/overview", momTok, nil)
	if st != 200 {
		t.Fatalf("overview failed: %d", st)
	}
	parentsList, _ := ov["parents"].([]any)
	if len(parentsList) != 2 {
		t.Fatalf("expected 2 parents in overview, got %d (%+v)", len(parentsList), parentsList)
	}

	// Update co-parent displayName, avatar_idx and password
	st, upd := doJSON(t, ts, "PATCH", "/api/parent/parents/"+dadID, momTok, map[string]any{
		"displayName": "超人爸爸", "avatar_idx": 7, "password": "newdad123",
	})
	if st != 200 || upd["parent"].(map[string]any)["display_name"] != "超人爸爸" {
		t.Fatalf("update co-parent failed: %d %+v", st, upd)
	}

	// Updated password works via unified login
	st, dadLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "coop_dad", "password": "newdad123",
	})
	if st != 200 || dadLogin["role"] != "parent" {
		t.Fatalf("updated co-parent login failed: %d %+v", st, dadLogin)
	}

	// Cannot delete currently logged-in parent itself
	st, _ = doJSON(t, ts, "DELETE", "/api/parent/parents/"+momID, momTok, nil)
	if st != 400 {
		t.Fatalf("expected 400 when deleting self, got %d", st)
	}

	// Can delete other co-parent in family
	st, _ = doJSON(t, ts, "DELETE", "/api/parent/parents/"+dadID, momTok, nil)
	if st != 200 {
		t.Fatalf("expected 200 deleting co-parent, got %d", st)
	}
	st, ovAfter := doJSON(t, ts, "GET", "/api/parent/overview", momTok, nil)
	if st != 200 || len(ovAfter["parents"].([]any)) != 1 {
		t.Fatalf("expected 1 parent remaining after delete: %d %+v", st, ovAfter)
	}
}

func TestAdminCredentialsAndPasswordReset(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "密码查看之家", "displayName": "妈妈", "username": "vis_mom", "password": "momPass1",
		"childName": "大宝", "childUsername": "vis_kid", "childPassword": "kidPass1",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	parentID := reg["parent"].(map[string]any)["id"].(string)
	childID := reg["firstChildId"].(string)
	momTok := reg["token"].(string)

	// Parent overview must NOT leak password_plain
	st, pOv := doJSON(t, ts, "GET", "/api/parent/overview", momTok, nil)
	if st != 200 {
		t.Fatalf("parent overview failed: %d", st)
	}
	if _, leaked := pOv["parents"].([]any)[0].(map[string]any)["password_plain"]; leaked {
		t.Fatalf("parent overview should not expose password_plain")
	}

	// Admin login and inspect credentials
	st, aLogin := doJSON(t, ts, "POST", "/api/auth/admin-login", "", map[string]any{
		"username": "admin", "password": "admin1234",
	})
	if st != 200 {
		t.Fatalf("admin login failed: %d", st)
	}
	adminTok := aLogin["token"].(string)

	st, aOv := doJSON(t, ts, "GET", "/api/admin/overview", adminTok, nil)
	if st != 200 {
		t.Fatalf("admin overview failed: %d", st)
	}
	fam := aOv["families"].([]any)[0].(map[string]any)
	admPar := fam["parents"].([]any)[0].(map[string]any)
	admKid := fam["children"].([]any)[0].(map[string]any)
	if admPar["username"] != "vis_mom" || admPar["password_plain"] != "momPass1" {
		t.Fatalf("expected admin to see parent credentials, got %+v", admPar)
	}
	if admKid["username"] != "vis_kid" || admKid["password_plain"] != "kidPass1" {
		t.Fatalf("expected admin to see child credentials, got %+v", admKid)
	}

	// Admin resets both passwords
	st, _ = doJSON(t, ts, "PATCH", "/api/admin/parents/"+parentID, adminTok, map[string]any{"password": "momNew99"})
	if st != 200 {
		t.Fatalf("admin reset parent password failed: %d", st)
	}
	st, _ = doJSON(t, ts, "PATCH", "/api/admin/children/"+childID, adminTok, map[string]any{"password": "kidNew99"})
	if st != 200 {
		t.Fatalf("admin reset child password failed: %d", st)
	}

	// New passwords visible in admin overview and usable for login
	st, aOv2 := doJSON(t, ts, "GET", "/api/admin/overview", adminTok, nil)
	if st != 200 {
		t.Fatalf("admin overview2 failed: %d", st)
	}
	fam2 := aOv2["families"].([]any)[0].(map[string]any)
	if fam2["parents"].([]any)[0].(map[string]any)["password_plain"] != "momNew99" {
		t.Fatalf("expected updated parent password_plain")
	}
	if fam2["children"].([]any)[0].(map[string]any)["password_plain"] != "kidNew99" {
		t.Fatalf("expected updated child password_plain")
	}
	st, pl := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "vis_mom", "password": "momNew99"})
	if st != 200 || pl["role"] != "parent" {
		t.Fatalf("parent login with reset password failed: %d %+v", st, pl)
	}
	st, cl := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "vis_kid", "password": "kidNew99"})
	if st != 200 || cl["role"] != "child" {
		t.Fatalf("child login with reset password failed: %d %+v", st, cl)
	}
}

func TestGroupChatHistoryLimitParam(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "历史条数之家", "displayName": "妈妈", "username": "lim_mom", "password": "pass1234",
		"childName": "小宝", "childUsername": "lim_kid", "childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)

	st, ov := doJSON(t, ts, "GET", "/api/parent/friends", momTok, nil)
	if st != 200 {
		t.Fatalf("friends failed: %d", st)
	}
	groups := ov["chat_groups"].([]any)
	grpID := groups[0].(map[string]any)["id"].(string)

	for i := 0; i < 5; i++ {
		st, _ = doJSON(t, ts, "POST", "/api/parent/chat/messages", momTok, map[string]any{
			"peerType": "group", "peerId": grpID, "msgType": "text", "text": fmt.Sprintf("msg-%d", i+1),
		})
		if st != 201 {
			t.Fatalf("send msg %d failed: %d", i+1, st)
		}
	}

	st, lim2 := doJSON(t, ts, "GET", "/api/parent/chat/messages?peerType=group&peerId="+grpID+"&limit=2", momTok, nil)
	if st != 200 {
		t.Fatalf("limit=2 failed: %d", st)
	}
	arr2 := lim2["messages"].([]any)
	if len(arr2) != 2 || arr2[0].(map[string]any)["text"] != "msg-4" || arr2[1].(map[string]any)["text"] != "msg-5" {
		t.Fatalf("expected latest 2 messages (msg-4, msg-5), got %+v", arr2)
	}

	st, limAll := doJSON(t, ts, "GET", "/api/parent/chat/messages?peerType=group&peerId="+grpID+"&limit=all", momTok, nil)
	if st != 200 {
		t.Fatalf("limit=all failed: %d", st)
	}
	arrAll := limAll["messages"].([]any)
	if len(arrAll) != 5 {
		t.Fatalf("expected all 5 messages with limit=all, got %d", len(arrAll))
	}
}

func TestPetHealthRecoveryBeforeGrowth(t *testing.T) {
	ts, store, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "康复成长之家", "displayName": "妈妈", "username": "heal_mom", "password": "pass1234",
		"childName": "糖糖", "childUsername": "heal_kid", "childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)
	childID := reg["firstChildId"].(string)

	st, cLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "heal_kid", "password": "pass1234",
	})
	if st != 200 {
		t.Fatalf("child login failed: %d", st)
	}
	kidTok := cLogin["token"].(string)

	// 创建两个任务：6 分、8 分
	st, t1Res := doJSON(t, ts, "POST", "/api/parent/tasks", momTok, map[string]any{
		"label": "练字", "pts": 6, "emoji": "✍️", "scope": "all",
	})
	if st != 201 {
		t.Fatalf("create task1 failed: %d %+v", st, t1Res)
	}
	t1ID := t1Res["id"].(string)

	st, t2Res := doJSON(t, ts, "POST", "/api/parent/tasks", momTok, map[string]any{
		"label": "朗读", "pts": 8, "emoji": "📖", "scope": "all",
	})
	if st != 201 {
		t.Fatalf("create task2 failed: %d %+v", st, t2Res)
	}
	t2ID := t2Res["id"].(string)

	today := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	// 先选择初始宠物，再将其设为虚弱状态(需10点恢复)，孩子初始 XP = 5
	st, stRes := doJSON(t, ts, "POST", "/api/child/starter-pet", kidTok, map[string]any{"speciesId": "b1", "date": today})
	if st != 200 || stRes["adopted_pet"] == nil {
		t.Fatalf("starter-pet in health test failed: %d %+v", st, stRes)
	}
	if err := store.db.WithTx(func(tx *Tx) error {
		if _, err := tx.Exec("UPDATE children SET xp = 5 WHERE id = ?", childID); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE child_pets SET pet_health = 'weak', heal_progress = 0, last_health_date = ? WHERE child_id = ? AND is_active = 1", today, childID)
		return err
	}); err != nil {
		t.Fatalf("seed weak state failed: %v", err)
	}

	// 1. 完成 6 分任务：应全部用于恢复 (0->6/10)，XP 仍为 5
	st, c1 := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{
		"taskId": t1ID, "date": today,
	})
	if st != 200 {
		t.Fatalf("checkin1 failed: %d %+v", st, c1)
	}
	if int(c1["healUsed"].(float64)) != 6 || int(c1["grownXp"].(float64)) != 0 || int(c1["newXp"].(float64)) != 5 {
		t.Fatalf("expected 6 heal / 0 growth / 5 xp, got %+v", c1)
	}
	ch1 := c1["state"].(map[string]any)["child"].(map[string]any)
	if ch1["pet_health"] != "weak" || int(ch1["heal_progress"].(float64)) != 6 || int(ch1["xp"].(float64)) != 5 {
		t.Fatalf("expected still weak 6/10 with xp=5, got %+v", ch1)
	}

	// 2. 完成 8 分任务：前 4 点恢复健康 (6->10->normal)，剩余 4 点用于成长 (5->9)
	st, c2 := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{
		"taskId": t2ID, "date": today,
	})
	if st != 200 {
		t.Fatalf("checkin2 failed: %d %+v", st, c2)
	}
	if int(c2["healUsed"].(float64)) != 4 || int(c2["grownXp"].(float64)) != 4 || int(c2["newXp"].(float64)) != 9 {
		t.Fatalf("expected 4 heal / 4 growth / 9 xp, got %+v", c2)
	}
	ch2 := c2["state"].(map[string]any)["child"].(map[string]any)
	if ch2["pet_health"] != "normal" || int(ch2["heal_progress"].(float64)) != 0 || int(ch2["xp"].(float64)) != 9 {
		t.Fatalf("expected recovered normal with xp=9, got %+v", ch2)
	}

	// 3. 设回生病状态(需20点恢复，已有进度19)，冒险胜利(+1)：恰好恢复健康，XP不额外增加
	if err := store.db.WithTx(func(tx *Tx) error {
		if _, err := tx.Exec("UPDATE children SET xp = 9 WHERE id = ?", childID); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE child_pets SET pet_health = 'sick', heal_progress = 19, last_health_date = ? WHERE child_id = ? AND is_active = 1", today, childID)
		return err
	}); err != nil {
		t.Fatalf("seed sick state failed: %v", err)
	}
	st, adv := doJSON(t, ts, "POST", "/api/child/adventure-win", kidTok, map[string]any{"date": today})
	if st != 200 {
		t.Fatalf("adventure-win failed: %d %+v", st, adv)
	}
	if int(adv["heal_used"].(float64)) != 1 || int(adv["grown_xp"].(float64)) != 0 || int(adv["new_xp"].(float64)) != 9 || adv["pet_health"] != "normal" {
		t.Fatalf("expected adventure 1pt to finish healing sick pet with xp=9, got %+v", adv)
	}
}

func TestMultiPhotoCheckinAndChildCheckinLogsFilter(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "三餐拍照家", "displayName": "妈妈", "username": "meal_mom", "password": "pass1234",
		"childName": "糯米", "childUsername": "meal_kid", "childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "meal_kid", "password": "pass1234"})
	if st != 200 {
		t.Fatalf("kid login failed: %d", st)
	}
	kidTok := kLogin["token"].(string)

	// 1. 家长创建支持拍照且每天最多 3 次的任务「好好吃饭」（如早/中/晚三顿）
	st, tRes := doJSON(t, ts, "POST", "/api/parent/tasks", momTok, map[string]any{
		"label": "好好吃饭", "pts": 2, "scope": "all", "require_photo": true, "max_photos": 3,
	})
	if st != 201 {
		t.Fatalf("create meal task failed: %d %+v", st, tRes)
	}
	mealTaskID := tRes["id"].(string)

	today := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	yesterday := time.Now().In(time.FixedZone("CST", 8*3600)).AddDate(0, 0, -1).Format("2006-01-02")
	tinyPNG := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

	// 2. 早饭直接打卡不拍照（允许不强制拍照），此时今日计数=1，未入 today_done_ids
	st, ck1 := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{
		"taskId": mealTaskID, "date": today,
	})
	if st != 200 {
		t.Fatalf("meal checkin 1 (without photo) failed: %d %+v", st, ck1)
	}
	st1 := ck1["state"].(map[string]any)
	cnt1 := int(st1["today_task_counts"].(map[string]any)[mealTaskID].(float64))
	if cnt1 != 1 {
		t.Fatalf("expected today_task_counts=1 after first meal, got %d", cnt1)
	}
	if len(st1["today_done_ids"].([]any)) != 0 {
		t.Fatalf("expected today_done_ids empty before reaching max_photos=3, got %+v", st1["today_done_ids"])
	}

	// 3. 午饭拍照打卡第 2 次 + 晚饭拍照打卡第 3 次（达到上限）
	st, ck2 := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{
		"taskId": mealTaskID, "date": today, "photoData": tinyPNG,
	})
	if st != 200 || ck2["hasPhoto"] != true {
		t.Fatalf("meal checkin 2 failed: %d %+v", st, ck2)
	}
	st, ck3 := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{
		"taskId": mealTaskID, "date": today, "photoData": tinyPNG,
	})
	if st != 200 {
		t.Fatalf("meal checkin 3 failed: %d %+v", st, ck3)
	}
	st3 := ck3["state"].(map[string]any)
	cnt3 := int(st3["today_task_counts"].(map[string]any)[mealTaskID].(float64))
	if cnt3 != 3 || len(st3["today_done_ids"].([]any)) != 1 {
		t.Fatalf("expected count=3 and done=1 after 3rd meal, got count=%d done=%+v", cnt3, st3["today_done_ids"])
	}

	// 第 4 次应被上限拦截
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{
		"taskId": mealTaskID, "date": today, "photoData": tinyPNG,
	})
	if st != 400 {
		t.Fatalf("expected 400 exceeding max_photos=3, got %d", st)
	}

	// 昨天补一条打卡验证按天/周筛选
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{
		"taskId": mealTaskID, "date": yesterday, "photoData": tinyPNG,
	})
	if st != 200 {
		t.Fatalf("yesterday checkin failed: %d", st)
	}

	// 4. 儿童端 /api/child/checkin-logs 默认/按天仅返回今天 3 条；按月汇总包含昨天共 4 条
	st, dayLogs := doJSON(t, ts, "GET", "/api/child/checkin-logs?period=day&date="+today, kidTok, nil)
	if st != 200 || len(dayLogs["logs"].([]any)) != 3 {
		t.Fatalf("expected 3 logs for today, got %d %+v", st, dayLogs)
	}
	sumDay := dayLogs["summary"].([]any)[0].(map[string]any)
	if int(sumDay["count"].(float64)) != 3 || int(sumDay["total_pts"].(float64)) != 6 {
		t.Fatalf("unexpected day summary: %+v", sumDay)
	}

	st, monthLogs := doJSON(t, ts, "GET", "/api/child/checkin-logs?period=month&date="+today, kidTok, nil)
	if st != 200 || len(monthLogs["logs"].([]any)) < 3 {
		t.Fatalf("expected month logs, got %d %+v", st, monthLogs)
	}

	// 5. 打完卡后仍可补传照片（之前 3 次打卡仅上传 2 张，可再补 1 张到 3/3），且不重复加分或虚增打卡次数
	st, sup1 := doJSON(t, ts, "POST", "/api/child/checkin-photo", kidTok, map[string]any{
		"taskId": mealTaskID, "date": today, "photoData": tinyPNG,
	})
	if st != 200 || sup1["hasPhoto"] != true || int(sup1["pts"].(float64)) != 0 {
		t.Fatalf("supplemental meal photo failed: %d %+v", st, sup1)
	}
	supSt := sup1["state"].(map[string]any)
	if int(supSt["today_task_counts"].(map[string]any)[mealTaskID].(float64)) != 3 {
		t.Fatalf("expected checkins unchanged at 3, got %+v", supSt["today_task_counts"])
	}
	if int(supSt["today_photo_counts"].(map[string]any)[mealTaskID].(float64)) != 3 {
		t.Fatalf("expected photo count=3, got %+v", supSt["today_photo_counts"])
	}
	// 达到 max_photos=3 上限后，不可继续补传
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin-photo", kidTok, map[string]any{
		"taskId": mealTaskID, "date": today, "photoData": tinyPNG,
	})
	if st != 400 {
		t.Fatalf("expected 400 when supplemental photo exceeds max_photos=3, got %d", st)
	}

	// 6. 单次打卡后连晒多张分享照（log_type="photo"），不计入打卡次数、不重复发放成长值
	st, shareTask := doJSON(t, ts, "POST", "/api/parent/tasks", momTok, map[string]any{
		"emoji": "🎹", "label": "练琴记录", "pts": 5, "scope": "all",
		"require_photo": true, "max_photos": 3,
	})
	if st != 201 {
		t.Fatalf("create shareTask failed: %d %+v", st, shareTask)
	}
	shareTaskID := shareTask["id"].(string)
	st, sc1 := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{
		"taskId": shareTaskID, "date": today, "photoData": tinyPNG,
	})
	if st != 200 {
		t.Fatalf("shareTask checkin 1 failed: %d %+v", st, sc1)
	}
	for i := 2; i <= 3; i++ {
		st, sp := doJSON(t, ts, "POST", "/api/child/checkin-photo", kidTok, map[string]any{
			"taskId": shareTaskID, "date": today, "photoData": tinyPNG,
		})
		if st != 200 || int(sp["pts"].(float64)) != 0 {
			t.Fatalf("supplemental share photo %d failed: %d %+v", i, st, sp)
		}
	}
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin-photo", kidTok, map[string]any{
		"taskId": shareTaskID, "date": today, "photoData": tinyPNG,
	})
	if st != 400 {
		t.Fatalf("expected 400 for 4th share photo, got %d", st)
	}
	st, shareDayLogs := doJSON(t, ts, "GET", "/api/child/checkin-logs?period=day&date="+today, kidTok, nil)
	if st != 200 {
		t.Fatalf("get day logs failed: %d", st)
	}
	foundShareSum := false
	for _, rawSum := range shareDayLogs["summary"].([]any) {
		sm := rawSum.(map[string]any)
		if sm["task_label"] == "练琴记录" {
			foundShareSum = true
			if int(sm["count"].(float64)) != 1 || int(sm["total_pts"].(float64)) != 5 {
				t.Fatalf("expected 1 checkin and 5 pts despite 3 shared photos, got %+v", sm)
			}
		}
	}
	if !foundShareSum {
		t.Fatalf("expected summary row for 练琴记录")
	}
}

func TestTimetableAndDiscoverModule(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "课表之家", "displayName": "妈妈", "username": "tt_mom", "password": "pass1234",
		"childName": "糖果", "childUsername": "tt_kid", "childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)

	st, ov := doJSON(t, ts, "GET", "/api/parent/overview", momTok, nil)
	if st != 200 {
		t.Fatalf("overview failed: %d", st)
	}
	kidID := ov["children"].([]any)[0].(map[string]any)["id"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "tt_kid", "password": "pass1234"})
	if st != 200 {
		t.Fatalf("kid login failed: %d", st)
	}
	kidTok := kLogin["token"].(string)

	// 1. 默认发现页应包含 timetable 模块
	today := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	st, cState := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidTok, nil)
	if st != 200 {
		t.Fatalf("child state failed: %d", st)
	}
	mods := cState["child"].(map[string]any)["discover_modules"].([]any)
	hasTT := false
	for _, m := range mods {
		if m == "timetable" {
			hasTT = true
		}
	}
	if !hasTT {
		t.Fatalf("expected default discover_modules to contain timetable, got %+v", mods)
	}

	// 2. 家长写入整周课表，儿童端读取并局部更新周二课表
	st, saved := doJSON(t, ts, "PUT", "/api/parent/children/"+kidID+"/timetable", momTok, map[string]any{
		"entries": []map[string]any{
			{"weekday": 1, "time_range": "08:00-08:40", "subject": "语文", "note": "带古诗本"},
			{"weekday": 1, "time_range": "08:50-09:30", "subject": "数学", "note": ""},
			{"weekday": 2, "time_range": "08:00-08:40", "subject": "英语", "note": "带单词卡"},
			{"weekday": 3, "time_range": "", "subject": "   ", "note": "空科目应被忽略"},
		},
	})
	if st != 200 || len(saved["entries"].([]any)) != 3 {
		t.Fatalf("parent save timetable failed: %d %+v", st, saved)
	}

	st, gotKid := doJSON(t, ts, "GET", "/api/child/timetable", kidTok, nil)
	if st != 200 || len(gotKid["entries"].([]any)) != 3 {
		t.Fatalf("child get timetable failed: %d %+v", st, gotKid)
	}

	// 儿童端仅覆盖更新周二（weekday=2）课表，周一课表应完整保留
	st, updTue := doJSON(t, ts, "PUT", "/api/child/timetable", kidTok, map[string]any{
		"weekday": 2,
		"entries": []map[string]any{
			{"time_range": "08:00-08:40", "subject": "体育", "note": "穿运动鞋带跳绳"},
			{"time_range": "08:50-09:30", "subject": "科学", "note": "带放大镜"},
		},
	})
	if st != 200 || len(updTue["entries"].([]any)) != 4 {
		t.Fatalf("child update tuesday failed: %d %+v", st, updTue)
	}
	entries := updTue["entries"].([]any)
	first := entries[0].(map[string]any)
	third := entries[2].(map[string]any)
	if int(first["weekday"].(float64)) != 1 || first["subject"] != "语文" || int(third["weekday"].(float64)) != 2 || third["subject"] != "体育" {
		t.Fatalf("unexpected timetable entries order/content: %+v", entries)
	}
}

func TestCheckinChallengesStreakBadgesAndAIRecommend(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "徽章之家", "displayName": "爸爸", "username": "ch_dad", "password": "pass1234",
		"childName": "可乐", "childUsername": "ch_kid", "childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	dadTok := reg["token"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "ch_kid", "password": "pass1234"})
	if st != 200 {
		t.Fatalf("kid login failed: %d", st)
	}
	kidTok := kLogin["token"].(string)

	// 1. 家长创建阅读任务并请求 AI/本地推荐徽章名
	st, taskRes := doJSON(t, ts, "POST", "/api/parent/tasks", dadTok, map[string]any{
		"emoji": "📖", "label": "睡前阅读15分钟", "pts": 3, "scope": "all",
	})
	if st != 201 {
		t.Fatalf("create task failed: %d %+v", st, taskRes)
	}
	readTaskID := taskRes["id"].(string)

	st, sugRes := doJSON(t, ts, "POST", "/api/parent/challenges/suggest-badge", dadTok, map[string]any{
		"task_label": "睡前阅读15分钟", "task_type": "normal", "target_days": 3,
	})
	if st != 200 || len(sugRes["suggestions"].([]any)) < 3 {
		t.Fatalf("suggest badge failed: %d %+v", st, sugRes)
	}
	firstSug := sugRes["suggestions"].([]any)[0].(map[string]any)

	// 2. 家长发布 3 天连续打卡挑战（带 +8 XP 和 +1 蛋券额外奖励）
	st, chRes := doJSON(t, ts, "POST", "/api/parent/challenges", dadTok, map[string]any{
		"task_id":       readTaskID,
		"target_days":   3,
		"badge_name":    firstSug["badge_name"],
		"badge_emoji":   firstSug["badge_emoji"],
		"bonus_xp":      8,
		"bonus_coupons": 1,
		"scope":         "all",
	})
	if st != 201 {
		t.Fatalf("create challenge failed: %d %+v", st, chRes)
	}
	chID := chRes["id"].(string)

	// 3. 第 1 天先打卡再领取挑战 -> 当天立即算第 1 天
	d1 := "2026-12-01"
	d2 := "2026-12-02"
	d4 := "2026-12-04" // 故意跳过 12-03 测试断签归零
	d5 := "2026-12-05"
	d6 := "2026-12-06"

	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": readTaskID, "date": d1})
	if st != 200 {
		t.Fatalf("d1 checkin failed: %d", st)
	}
	st, claimRes := doJSON(t, ts, "POST", "/api/child/challenges/claim", kidTok, map[string]any{
		"challengeId": chID, "date": d1,
	})
	if st != 200 {
		t.Fatalf("claim failed: %d %+v", st, claimRes)
	}
	claimed := claimRes["challenge"].(map[string]any)
	if int(claimed["current_streak"].(float64)) != 1 || claimed["today_checked"] != true {
		t.Fatalf("expected streak=1 on claim day when already checked in, got %+v", claimed)
	}

	// 4. 第 2 天连续打卡 -> streak=2；随后撤销第 2 天打卡 -> 回退到 streak=1；再重打恢复 streak=2
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": readTaskID, "date": d2})
	if st != 200 {
		t.Fatalf("d2 checkin failed: %d", st)
	}
	st, _ = doJSON(t, ts, "POST", "/api/child/undo", kidTok, map[string]any{"date": d2})
	if st != 200 {
		t.Fatalf("d2 undo failed: %d", st)
	}
	st, boardAfterUndo := doJSON(t, ts, "GET", "/api/child/challenges?date="+d2, kidTok, nil)
	if st != 200 || int(boardAfterUndo["active"].([]any)[0].(map[string]any)["current_streak"].(float64)) != 1 {
		t.Fatalf("expected streak reverted to 1 after undo, got %+v", boardAfterUndo)
	}
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": readTaskID, "date": d2})
	if st != 200 {
		t.Fatalf("d2 re-checkin failed: %d", st)
	}

	// 5. 跳过 12-03，到 12-04 打卡 -> 断签归零后重计为 1
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": readTaskID, "date": d4})
	if st != 200 {
		t.Fatalf("d4 checkin failed: %d", st)
	}
	st, boardD4 := doJSON(t, ts, "GET", "/api/child/challenges?date="+d4, kidTok, nil)
	if st != 200 || int(boardD4["active"].([]any)[0].(map[string]any)["current_streak"].(float64)) != 1 {
		t.Fatalf("expected streak reset to 1 after gap day, got %+v", boardD4)
	}

	// 6. 12-05 (第 2 天) -> 12-06 (第 3 天达标解锁徽章 + 奖励 +8 XP 与 +1 蛋券，并自动佩戴到小屋)
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": readTaskID, "date": d5})
	if st != 200 {
		t.Fatalf("d5 checkin failed: %d", st)
	}
	st, ck6 := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": readTaskID, "date": d6})
	if st != 200 {
		t.Fatalf("d6 checkin failed: %d", st)
	}
	unlocked := ck6["unlocked_challenges"].([]any)
	if len(unlocked) != 1 {
		t.Fatalf("expected 1 unlocked challenge on day 3, got %+v", ck6)
	}
	st6Child := ck6["state"].(map[string]any)["child"].(map[string]any)
	// 5 checkins * 3 pts + 8 bonus_xp = 23 XP; 1 coupon
	if int(st6Child["xp"].(float64)) != 23 || int(st6Child["coupons"].(float64)) != 1 || int(st6Child["badge_count"].(float64)) != 1 {
		t.Fatalf("expected xp=23 coupons=1 badge_count=1, got %+v", st6Child)
	}
	eqBadge, ok := st6Child["equipped_badge"].(map[string]any)
	if !ok || eqBadge["badge_name"] != firstSug["badge_name"] {
		t.Fatalf("expected first won badge auto-equipped, got %+v", st6Child["equipped_badge"])
	}
	ccID := eqBadge["id"].(string)

	// 7. 儿童端支持卸下并重新佩戴徽章
	st, unequipRes := doJSON(t, ts, "POST", "/api/child/badge/equip", kidTok, map[string]any{"badgeId": "", "date": d6})
	if st != 200 || unequipRes["state"].(map[string]any)["child"].(map[string]any)["equipped_badge"] != nil {
		t.Fatalf("expected badge unequipped, got %d %+v", st, unequipRes)
	}
	st, reequipRes := doJSON(t, ts, "POST", "/api/child/badge/equip", kidTok, map[string]any{"badgeId": ccID, "date": d6})
	if st != 200 || reequipRes["state"].(map[string]any)["child"].(map[string]any)["equipped_badge"] == nil {
		t.Fatalf("expected badge re-equipped, got %d %+v", st, reequipRes)
	}
}

func TestAdventureTaskBadgeTiersAndInlineChallengeState(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "冒险徽章家", "displayName": "妈妈", "username": "adv_mom", "password": "pass1234",
		"childName": "跳跳", "childUsername": "adv_kid", "childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "adv_kid", "password": "pass1234"})
	if st != 200 {
		t.Fatalf("kid login failed: %d", st)
	}
	kidTok := kLogin["token"].(string)

	// 1. 家长创建「仅周一重复」的冒险闯关任务（普通及以上难度、需胜 2 场）
	st, advTask := doJSON(t, ts, "POST", "/api/parent/tasks", momTok, map[string]any{
		"emoji":          "⚔️",
		"label":          "勇闯拖延怪城堡",
		"pts":            5,
		"scope":          "all",
		"task_type":      "adventure",
		"min_difficulty": "normal",
		"target_count":   2,
		"repeat_mode":    "weekly",
		"repeat_days":    "1", // 仅周一
	})
	if st != 201 {
		t.Fatalf("create adventure task failed: %d %+v", st, advTask)
	}
	advTaskID := advTask["id"].(string)

	// 2. AI/兜底推荐银牌徽章名 & 发布银牌挑战（目标 2 天，先测第 1 天内联展示与胜场验证）
	st, sugRes := doJSON(t, ts, "POST", "/api/parent/challenges/suggest-badge", momTok, map[string]any{
		"task_label":     "勇闯拖延怪城堡",
		"task_type":      "adventure",
		"target_days":    1,
		"badge_tier":     "silver",
		"min_difficulty": "normal",
	})
	if st != 200 || len(sugRes["suggestions"].([]any)) < 3 {
		t.Fatalf("suggest adventure badge failed: %d %+v", st, sugRes)
	}

	st, chRes := doJSON(t, ts, "POST", "/api/parent/challenges", momTok, map[string]any{
		"task_id":     advTaskID,
		"target_days": 1,
		"badge_name":  "银甲勇者",
		"badge_emoji": "🥈",
		"badge_tier":  "silver",
		"bonus_xp":    5,
		"scope":       "all",
	})
	if st != 201 {
		t.Fatalf("create silver challenge failed: %d %+v", st, chRes)
	}
	chID := chRes["id"].(string)

	// 2026-12-02 是周三（weekday=3）：未领取挑战前，非排期日 tasks 不含该任务，且 available_challenge_count == 1
	wed := "2026-12-02"
	st, stBefore := doJSON(t, ts, "GET", "/api/child/state?date="+wed, kidTok, nil)
	if st != 200 {
		t.Fatalf("child state before claim failed: %d", st)
	}
	if int(stBefore["available_challenge_count"].(float64)) != 1 {
		t.Fatalf("expected available_challenge_count=1, got %+v", stBefore["available_challenge_count"])
	}
	for _, item := range stBefore["tasks"].([]any) {
		if item.(map[string]any)["id"] == advTaskID {
			t.Fatalf("off-schedule adventure task should not appear before claiming challenge")
		}
	}

	// 3. 孩子领取挑战 -> 非排期周三仍会在今日任务显示该挑战关联任务，且 active_challenges 含 badge_tier=silver
	st, _ = doJSON(t, ts, "POST", "/api/child/challenges/claim", kidTok, map[string]any{
		"challengeId": chID, "date": wed,
	})
	if st != 200 {
		t.Fatalf("claim adventure challenge failed: %d", st)
	}
	st, stAfterClaim := doJSON(t, ts, "GET", "/api/child/state?date="+wed, kidTok, nil)
	if st != 200 {
		t.Fatalf("child state after claim failed: %d", st)
	}
	if int(stAfterClaim["available_challenge_count"].(float64)) != 0 {
		t.Fatalf("expected available_challenge_count=0 after claim, got %+v", stAfterClaim["available_challenge_count"])
	}
	activeChs := stAfterClaim["active_challenges"].([]any)
	if len(activeChs) != 1 || activeChs[0].(map[string]any)["badge_tier"] != "silver" {
		t.Fatalf("expected 1 active silver challenge, got %+v", activeChs)
	}
	foundAdvTask := false
	for _, item := range stAfterClaim["tasks"].([]any) {
		tm := item.(map[string]any)
		if tm["id"] == advTaskID {
			foundAdvTask = true
			if tm["min_difficulty"] != "normal" || int(tm["target_count"].(float64)) != 2 {
				t.Fatalf("unexpected adventure task fields: %+v", tm)
			}
		}
	}
	if !foundAdvTask {
		t.Fatalf("expected claimed challenge task to be included in today's tasks even off-schedule")
	}

	// 4. 胜场不足时不允许打卡；先刷满 10 点每日冒险 XP 上限（用 easy 不满足 normal 门槛），再赢 normal+hard 仍计入胜场！
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": advTaskID, "date": wed})
	if st != 400 {
		t.Fatalf("expected 400 when qualifying adventure wins < target_count, got %d", st)
	}
	for i := 0; i < 10; i++ {
		st, _ = doJSON(t, ts, "POST", "/api/child/adventure-win", kidTok, map[string]any{"date": wed, "difficulty": "easy"})
		if st != 200 {
			t.Fatalf("easy win #%d failed: %d", i, st)
		}
	}
	// 10 个 easy 胜场不满足 min_difficulty=normal
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": advTaskID, "date": wed})
	if st != 400 {
		t.Fatalf("expected 400 when only easy wins exist for normal requirement, got %d", st)
	}

	// 已达每日 10 XP 上限后继续赢 1 场 normal + 1 场 hard，earned_xp 应为 0 但 today_wins_by_diff 累计！
	st, wNorm := doJSON(t, ts, "POST", "/api/child/adventure-win", kidTok, map[string]any{"date": wed, "difficulty": "normal"})
	if st != 200 || int(wNorm["earned_xp"].(float64)) != 0 || wNorm["reached_limit"] != true {
		t.Fatalf("expected normal win past cap to earn 0 xp, got %d %+v", st, wNorm)
	}
	st, wHard := doJSON(t, ts, "POST", "/api/child/adventure-win", kidTok, map[string]any{"date": wed, "difficulty": "hard"})
	if st != 200 {
		t.Fatalf("hard win past cap failed: %d", st)
	}
	byDiff := wHard["today_wins_by_diff"].(map[string]any)
	if int(byDiff["easy"].(float64)) != 10 || int(byDiff["normal"].(float64)) != 1 || int(byDiff["hard"].(float64)) != 1 {
		t.Fatalf("unexpected today_wins_by_diff: %+v", byDiff)
	}

	// 5. 达标后完成冒险任务打卡 -> 自动解锁并佩戴银牌徽章
	st, ckRes := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": advTaskID, "date": wed})
	if st != 200 {
		t.Fatalf("qualified adventure checkin failed: %d %+v", st, ckRes)
	}
	unlocked := ckRes["unlocked_challenges"].([]any)
	if len(unlocked) != 1 || unlocked[0].(map[string]any)["badge_tier"] != "silver" {
		t.Fatalf("expected 1 silver unlocked challenge, got %+v", unlocked)
	}
	eqBadge := ckRes["state"].(map[string]any)["child"].(map[string]any)["equipped_badge"].(map[string]any)
	if eqBadge["badge_tier"] != "silver" || eqBadge["badge_name"] != "银甲勇者" {
		t.Fatalf("expected equipped silver badge, got %+v", eqBadge)
	}
}

func TestFamilyHealthRecordsPermissionsBmiAndMetricsConfig(t *testing.T) {
	ts, _, _ := newTestServer(t)

	// 1. 注册家庭：初始家长默认 is_owner=true、can_manage_tasks=true、can_manage_family=true、health_role=editor
	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName": "健康守护家", "displayName": "妈妈", "username": "h_mom", "password": "pass1234",
		"childName": "安安", "childUsername": "h_kid", "childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)
	momID := reg["parent"].(map[string]any)["id"].(string)
	kidID := reg["firstChildId"].(string)
	momPar := reg["parent"].(map[string]any)
	if momPar["health_role"] != "editor" || momPar["is_owner"] != true || momPar["can_manage_tasks"] != true || momPar["can_manage_family"] != true {
		t.Fatalf("expected founding parent full owner permissions, got %+v", momPar)
	}

	// 2. 初始家长添加「仅查看」家长（爷爷）：关闭「任务」「家庭」标签使能开关，健康模块仅本人可记
	st, gpRes := doJSON(t, ts, "POST", "/api/parent/parents", momTok, map[string]any{
		"username": "h_grandpa", "displayName": "爷爷", "password": "pass1234",
		"health_role": "viewer", "can_manage_tasks": false, "can_manage_family": false,
	})
	if st != 201 || gpRes["health_role"] != "viewer" || gpRes["can_manage_tasks"] != false || gpRes["can_manage_family"] != false || gpRes["is_owner"] != false {
		t.Fatalf("add viewer parent failed: %d %+v", st, gpRes)
	}
	gpID := gpRes["id"].(string)

	st, gpLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "h_grandpa", "password": "pass1234"})
	if st != 200 || gpLogin["parent"].(map[string]any)["health_role"] != "viewer" || gpLogin["parent"].(map[string]any)["can_manage_tasks"] != false {
		t.Fatalf("viewer login failed: %d %+v", st, gpLogin)
	}
	gpTok := gpLogin["token"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "h_kid", "password": "pass1234"})
	if st != 200 {
		t.Fatalf("kid login failed: %d", st)
	}
	kidTok := kLogin["token"].(string)

	// 不能关闭初始家长自己的权限或降级健康权
	st, _ = doJSON(t, ts, "PATCH", "/api/parent/parents/"+momID, momTok, map[string]any{"can_manage_tasks": false})
	if st != 400 {
		t.Fatalf("expected 400 when disabling founding owner's task tab, got %d", st)
	}

	// 3. 只读家长（爷爷）因关闭了「任务」和「家庭」使能开关且无他人健康写权限，不可新建任务/改家庭/改他人健康，也不可自行打开开关，但可记录与修改本人血压！
	st, _ = doJSON(t, ts, "POST", "/api/parent/tasks", gpTok, map[string]any{"label": "违规任务", "pts": 2})
	if st != 403 {
		t.Fatalf("expected 403 when tasks tab disabled for parent, got %d", st)
	}
	st, _ = doJSON(t, ts, "PATCH", "/api/parent/children/"+kidID, gpTok, map[string]any{"age": 8})
	if st != 403 {
		t.Fatalf("expected 403 when family tab disabled for parent, got %d", st)
	}
	st, _ = doJSON(t, ts, "PATCH", "/api/parent/parents/"+gpID, gpTok, map[string]any{"can_manage_tasks": true, "health_role": "editor"})
	if st != 403 {
		t.Fatalf("expected 403 for non-owner self-escalating tab/role permissions, got %d", st)
	}
	st, _ = doJSON(t, ts, "POST", "/api/parent/health/records", gpTok, map[string]any{
		"member_type": "child", "member_id": kidID, "metric_type": "height", "val1": 130.0,
		"measured_date": "2026-12-07", "measured_time": "08:00",
	})
	if st != 403 {
		t.Fatalf("expected 403 for viewer adding child health record, got %d", st)
	}

	// 初始家长可单独为爷爷打开「任务」标签使能（同时保持「家庭」关闭及仅记本人健康）
	st, updGpTasks := doJSON(t, ts, "PATCH", "/api/parent/parents/"+gpID, momTok, map[string]any{"can_manage_tasks": true})
	if st != 200 || updGpTasks["parent"].(map[string]any)["can_manage_tasks"] != true || updGpTasks["parent"].(map[string]any)["can_manage_family"] != false {
		t.Fatalf("owner enabling grandpa task tab failed: %d %+v", st, updGpTasks)
	}
	st, gpTaskOk := doJSON(t, ts, "POST", "/api/parent/tasks", gpTok, map[string]any{"label": "爷爷布置跳绳", "pts": 3})
	if st != 201 {
		t.Fatalf("expected grandpa can create task once task tab enabled: %d %+v", st, gpTaskOk)
	}
	// 但因「家庭」开关仍关闭，依旧无法修改家庭孩子档案
	st, _ = doJSON(t, ts, "PATCH", "/api/parent/children/"+kidID, gpTok, map[string]any{"age": 9})
	if st != 403 {
		t.Fatalf("expected 403 while family tab disabled, got %d", st)
	}

	st, gpSelfRec := doJSON(t, ts, "POST", "/api/parent/health/records", gpTok, map[string]any{
		"member_type": "parent", "member_id": gpID, "metric_type": "blood_pressure",
		"val1": 128, "val2": 82, "val3": 74, "context_tag": "静息",
		"measured_date": "2026-12-07", "measured_time": "08:10",
	})
	if st != 201 {
		t.Fatalf("expected viewer able to log own BP, got %d %+v", st, gpSelfRec)
	}
	gpRecID := gpSelfRec["record"].(map[string]any)["id"].(string)
	st, _ = doJSON(t, ts, "PATCH", "/api/parent/health/records/"+gpRecID, gpTok, map[string]any{"val1": 124, "val2": 80})
	if st != 200 {
		t.Fatalf("expected viewer able to edit own BP record, got %d", st)
	}

	// 4. 默认儿童端禁止直接记录血压/血糖，仅开放身高/体重/体温/视力，且自动算 BMI
	st, _ = doJSON(t, ts, "POST", "/api/child/health/records", kidTok, map[string]any{
		"metric_type": "blood_pressure", "val1": 100, "val2": 65, "measured_date": "2026-12-07",
	})
	if st != 403 {
		t.Fatalf("expected 403 when child tries BP before parent enables it, got %d", st)
	}

	st, hRes := doJSON(t, ts, "POST", "/api/child/health/records", kidTok, map[string]any{
		"metric_type": "height", "val1": 130.0, "measured_date": "2026-12-07", "measured_time": "08:00",
	})
	if st != 201 {
		t.Fatalf("child record height failed: %d %+v", st, hRes)
	}
	st, wRes := doJSON(t, ts, "POST", "/api/child/health/records", kidTok, map[string]any{
		"metric_type": "weight", "val1": 27.0, "measured_date": "2026-12-07", "measured_time": "08:05",
	})
	if st != 201 {
		t.Fatalf("child record weight failed: %d %+v", st, wRes)
	}
	st, kHealth := doJSON(t, ts, "GET", "/api/child/health?range=30d", kidTok, nil)
	if st != 200 {
		t.Fatalf("child get health failed: %d", st)
	}
	bmiObj, ok := kHealth["bmi"].(map[string]any)
	if !ok || int(bmiObj["bmi"].(float64)*10+0.5) != 160 {
		t.Fatalf("expected child BMI 16.0 (27 / 1.3^2), got %+v", kHealth["bmi"])
	}
	if len(kHealth["bmi_series"].([]any)) != 1 {
		t.Fatalf("expected 1 bmi_series point, got %+v", kHealth["bmi_series"])
	}

	// 爷爷（viewer）可以查看安安的健康记录与 BMI，且 can_edit=false
	st, gpViewKid := doJSON(t, ts, "GET", "/api/parent/health?memberType=child&memberId="+kidID+"&range=30d", gpTok, nil)
	if st != 200 {
		t.Fatalf("viewer get child health failed: %d %+v", st, gpViewKid)
	}
	if gpViewKid["selected_member"].(map[string]any)["can_edit"] != false || len(gpViewKid["records"].([]any)) != 2 {
		t.Fatalf("expected viewer to see kid's 2 records with can_edit=false, got %+v", gpViewKid)
	}

	// 5. 妈妈（editor）为自己记录一条私密血糖 + 为安安记录体温 + 给安安开启血压/血糖配置
	st, momPriv := doJSON(t, ts, "POST", "/api/parent/health/records", momTok, map[string]any{
		"member_type": "parent", "member_id": momID, "metric_type": "blood_sugar",
		"val1": 5.3, "context_tag": "空腹", "measured_date": "2026-12-07", "private_only": true,
	})
	if st != 201 {
		t.Fatalf("mom private sugar failed: %d %+v", st, momPriv)
	}
	// 爷爷看不到妈妈标记 private_only 的记录
	st, gpViewMom := doJSON(t, ts, "GET", "/api/parent/health?memberType=parent&memberId="+momID+"&range=30d", gpTok, nil)
	if st != 200 || len(gpViewMom["records"].([]any)) != 0 {
		t.Fatalf("expected private_only record hidden from co-parent, got %+v", gpViewMom)
	}
	// 妈妈本人能看到爷爷的非私密血压记录，且因妈妈是 editor 所以 can_edit=true
	st, momViewGp := doJSON(t, ts, "GET", "/api/parent/health?memberType=parent&memberId="+gpID+"&range=30d", momTok, nil)
	if st != 200 || len(momViewGp["records"].([]any)) != 1 || momViewGp["selected_member"].(map[string]any)["can_edit"] != true {
		t.Fatalf("expected editor to see & edit grandpa's BP record, got %+v", momViewGp)
	}

	// 妈妈代安安录体温 -> 安安自己无权删除妈妈录的记录，但有权删除自己录的记录
	st, momKidTemp := doJSON(t, ts, "POST", "/api/parent/health/records", momTok, map[string]any{
		"member_type": "child", "member_id": kidID, "metric_type": "temperature",
		"val1": 37.8, "context_tag": "耳温", "status_tag": "发热观察", "measured_date": "2026-12-07",
	})
	if st != 201 {
		t.Fatalf("mom add kid temp failed: %d %+v", st, momKidTemp)
	}
	momKidTempID := momKidTemp["record"].(map[string]any)["id"].(string)
	st, _ = doJSON(t, ts, "DELETE", "/api/child/health/records/"+momKidTempID, kidTok, nil)
	if st != 403 {
		t.Fatalf("expected child cannot delete parent-recorded entry, got %d", st)
	}
	kidHeightID := hRes["record"].(map[string]any)["id"].(string)
	st, _ = doJSON(t, ts, "DELETE", "/api/child/health/records/"+kidHeightID, kidTok, nil)
	if st != 200 {
		t.Fatalf("expected child can delete own height entry, got %d", st)
	}

	// 妈妈给安安开放血糖后，安安可以正常记录餐后血糖
	st, _ = doJSON(t, ts, "PATCH", "/api/parent/children/"+kidID, momTok, map[string]any{
		"health_metrics": []string{"height", "weight", "temperature", "vision", "blood_sugar"},
	})
	if st != 200 {
		t.Fatalf("enable child blood_sugar failed: %d", st)
	}
	st, kidSugar := doJSON(t, ts, "POST", "/api/child/health/records", kidTok, map[string]any{
		"metric_type": "blood_sugar", "val1": 6.4, "context_tag": "餐后2小时", "measured_date": "2026-12-07",
	})
	if st != 201 {
		t.Fatalf("child blood_sugar after enable failed: %d %+v", st, kidSugar)
	}

	// AI 健康小结返回带免责声明的摘要
	st, aiSum := doJSON(t, ts, "POST", "/api/parent/health/ai-summary", momTok, map[string]any{
		"memberType": "child", "memberId": kidID, "range": "30d",
	})
	if st != 200 || aiSum["summary"] == "" || aiSum["disclaimer"] == "" {
		t.Fatalf("expected health ai-summary response with disclaimer, got %d %+v", st, aiSum)
	}
}

func TestDiscoverModulesLegacyHealthBackfillMigration(t *testing.T) {
	ts, stStore, _ := newTestServer(t)

	stReg, fam := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "发现页升级之家",
		"displayName":   "爸爸",
		"username":      "legacy_dad",
		"password":      "pass1234",
		"childName":     "乐乐",
		"childUsername": "legacy_kid_a",
		"childPassword": "pass1234",
	})
	if stReg != 201 {
		t.Fatalf("register-family failed: %d %+v", stReg, fam)
	}
	dadTok := fam["token"].(string)
	kidLegacyID := fam["firstChildId"].(string)

	st2, kEmptyRes := doJSON(t, ts, "POST", "/api/parent/children", dadTok, map[string]any{
		"name": "朵朵", "username": "legacy_kid_b", "password": "pass1234",
	})
	if st2 != 201 {
		t.Fatalf("create second child failed: %d %+v", st2, kEmptyRes)
	}
	kidEmptyID := kEmptyRes["id"].(string)

	// 模拟老版本升级前场景：尚未记录迁移标记，乐乐保存过不含 health/dino_word 的 6 模块，朵朵被家长清空为 []
	if err := stStore.db.WithTx(func(tx *Tx) error {
		if _, err := tx.Exec("DELETE FROM system_settings WHERE key IN ('migrated_discover_health_v1', 'migrated_discover_dino_v1')"); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE children SET discover_modules = '["focus","adventure","dex","rope_jump","timetable","challenges"]' WHERE id = ?`, kidLegacyID); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE children SET discover_modules = '[]' WHERE id = ?`, kidEmptyID)
		return err
	}); err != nil {
		t.Fatalf("seed legacy state failed: %v", err)
	}

	if err := stStore.initSchema(); err != nil {
		t.Fatalf("re-run initSchema migration failed: %v", err)
	}

	_, kl := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "legacy_kid_a", "password": "pass1234"})
	kidLegacyTok := kl["token"].(string)
	_, ke := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "legacy_kid_b", "password": "pass1234"})
	kidEmptyTok := ke["token"].(string)

	today := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	_, stA := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidLegacyTok, nil)
	modsA := stA["child"].(map[string]any)["discover_modules"].([]any)
	hasHealthA, hasDinoA := false, false
	for _, m := range modsA {
		if m == "health" {
			hasHealthA = true
		}
		if m == "dino_word" {
			hasDinoA = true
		}
	}
	if !hasHealthA || !hasDinoA || len(modsA) != len(DefaultDiscoverModules) {
		t.Fatalf("expected legacy child to receive health & dino_word backfill, got %+v", modsA)
	}

	_, stB := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidEmptyTok, nil)
	modsB := stB["child"].(map[string]any)["discover_modules"].([]any)
	if len(modsB) != 0 {
		t.Fatalf("expected explicitly cleared [] discover_modules to remain empty, got %+v", modsB)
	}

	// 迁移完成后，若家长之后主动关闭 health/dino_word 并重启服务，不应再被强制恢复
	stPatch, _ := doJSON(t, ts, "PATCH", "/api/parent/children/"+kidLegacyID, dadTok, map[string]any{
		"discover_modules": []string{"focus", "dex"},
	})
	if stPatch != 200 {
		t.Fatalf("parent disable modules failed: %d", stPatch)
	}
	if err := stStore.initSchema(); err != nil {
		t.Fatalf("second initSchema failed: %v", err)
	}
	_, stA2 := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidLegacyTok, nil)
	modsA2 := stA2["child"].(map[string]any)["discover_modules"].([]any)
	if len(modsA2) != 2 || modsA2[0] != "focus" || modsA2[1] != "dex" {
		t.Fatalf("expected manual parent toggle without health/dino_word to persist across restarts, got %+v", modsA2)
	}
}

func TestDinoWordManifestAndBundleStreaming(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	stStore, err := NewStore(dbPath, filepath.Join(dir, "releases"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	t.Cleanup(func() { _ = stStore.Close() })

	gamesDir := filepath.Join(dir, "games")
	dinoDir := filepath.Join(gamesDir, "dino-word")
	if err := os.MkdirAll(dinoDir, 0o755); err != nil {
		t.Fatalf("mkdir dinoDir failed: %v", err)
	}

	app := NewAppServer(stStore, "")
	app.gamesDir = gamesDir
	ts := httptest.NewServer(app)
	t.Cleanup(ts.Close)

	// 1. 尚未部署资源目录时 manifest 返回 available=false
	st0, mf0 := doJSON(t, ts, "GET", "/api/games/dino-word/manifest", "", nil)
	if st0 != 200 || mf0["available"] != false {
		t.Fatalf("expected unavailable manifest when assets missing, got %d %+v", st0, mf0)
	}

	// 2. 写入分片 gzip 资源与 manifest.json
	rawHTML := "<!DOCTYPE html><html><title>恐龙岛救援队</title><body>dino</body></html>"
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write([]byte(rawHTML))
	_ = gzw.Close()
	gzBytes := gzBuf.Bytes()
	mid := len(gzBytes) / 2
	if err := os.WriteFile(filepath.Join(dinoDir, "part.00"), gzBytes[:mid], 0o644); err != nil {
		t.Fatalf("write part0 failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dinoDir, "part.01"), gzBytes[mid:], 0o644); err != nil {
		t.Fatalf("write part1 failed: %v", err)
	}
	rawSum := sha256.Sum256([]byte(rawHTML))
	gzSum := sha256.Sum256(gzBytes)
	mfJSON := fmt.Sprintf(`{"id":"dino_word","title":"恐龙岛救援队","version":"test-v1","raw_bytes":%d,"raw_sha256":"%x","gz_bytes":%d,"gz_sha256":"%x","parts":["part.00","part.01"]}`,
		len(rawHTML), rawSum, len(gzBytes), gzSum)
	if err := os.WriteFile(filepath.Join(dinoDir, "manifest.json"), []byte(mfJSON), 0o644); err != nil {
		t.Fatalf("write manifest failed: %v", err)
	}

	st1, mf1 := doJSON(t, ts, "GET", "/api/games/dino-word/manifest", "", nil)
	if st1 != 200 || mf1["available"] != true || mf1["version"] != "test-v1" || mf1["bundle_url"] != "/games/dino-word/bundle.gz" {
		t.Fatalf("expected available manifest, got %d %+v", st1, mf1)
	}

	// 3. /games/dino-word/bundle.gz 返回完整拼接后的 gzip 包并支持 ETag 304
	resp, err := http.Get(ts.URL + "/games/dino-word/bundle.gz")
	if err != nil {
		t.Fatalf("GET bundle.gz failed: %v", err)
	}
	gotGz, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Equal(gotGz, gzBytes) {
		t.Fatalf("bundle.gz mismatch: status=%d len=%d want=%d", resp.StatusCode, len(gotGz), len(gzBytes))
	}
	etag := resp.Header.Get("ETag")
	req304, _ := http.NewRequest("GET", ts.URL+"/games/dino-word/bundle.gz", nil)
	req304.Header.Set("If-None-Match", etag)
	resp304, err := http.DefaultClient.Do(req304)
	if err != nil {
		t.Fatalf("ETag check failed: %v", err)
	}
	_ = resp304.Body.Close()
	if resp304.StatusCode != 304 {
		t.Fatalf("expected 304 Not Modified for matching ETag, got %d", resp304.StatusCode)
	}

	// 4. 直接访问 /games/dino-word/index.html（无 Accept-Encoding: gzip）流式解压返回 HTML
	reqHTML, _ := http.NewRequest("GET", ts.URL+"/games/dino-word/index.html", nil)
	reqHTML.Header.Set("Accept-Encoding", "identity")
	respHTML, err := http.DefaultClient.Do(reqHTML)
	if err != nil {
		t.Fatalf("GET index.html failed: %v", err)
	}
	gotHTML, _ := io.ReadAll(respHTML.Body)
	_ = respHTML.Body.Close()
	if respHTML.StatusCode != 200 || string(gotHTML) != rawHTML {
		t.Fatalf("index.html mismatch: status=%d got=%q", respHTML.StatusCode, string(gotHTML))
	}

	// 5. 测试后台一键从源网址同步恐龙识字包与恢复默认
	updatedHTML := "<!DOCTYPE html><html><title>恐龙岛救援队 v2</title><body>" + strings.Repeat("新关卡识字内容 ", 30) + "</body></html>"
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(updatedHTML))
	}))
	t.Cleanup(mockUpstream.Close)

	app.syncDinoDir = filepath.Join(dir, "data_games", "dino-word")
	_, admLogin := doJSON(t, ts, "POST", "/api/auth/admin-login", "", map[string]any{"username": "admin", "password": "admin1234"})
	admTok := admLogin["token"].(string)

	stSync, syncRes := doJSON(t, ts, "POST", "/api/admin/games/dino-word/sync", admTok, map[string]any{
		"source_url": mockUpstream.URL,
	})
	if stSync != 200 || syncRes["ok"] != true || syncRes["changed"] != true {
		t.Fatalf("admin dino sync failed: %d %+v", stSync, syncRes)
	}
	_, mfAfter := doJSON(t, ts, "GET", "/api/games/dino-word/manifest", "", nil)
	if mfAfter["source_mode"] != "synced" || mfAfter["title"] != "恐龙岛救援队 v2" {
		t.Fatalf("expected synced manifest after admin sync, got %+v", mfAfter)
	}
	// 再次同步同一份内容时 changed 应为 false
	stSync2, syncRes2 := doJSON(t, ts, "POST", "/api/admin/games/dino-word/sync", admTok, map[string]any{})
	if stSync2 != 200 || syncRes2["changed"] != false {
		t.Fatalf("expected unchanged second sync, got %d %+v", stSync2, syncRes2)
	}
	// 恢复内置版本后回到 bundled 模式
	stReset, _ := doJSON(t, ts, "DELETE", "/api/admin/games/dino-word/sync", admTok, nil)
	if stReset != 200 {
		t.Fatalf("reset dino sync failed: %d", stReset)
	}
	_, mfReset := doJSON(t, ts, "GET", "/api/games/dino-word/manifest", "", nil)
	if mfReset["source_mode"] != "bundled" {
		t.Fatalf("expected bundled source_mode after reset, got %+v", mfReset)
	}
}

func TestPerPetIndependentGrowthFromEgg(t *testing.T) {
	ts, _, _ := newTestServer(t)

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "蛋蛋成长之家",
		"displayName":   "妈妈",
		"username":      "mom_petxp",
		"password":      "123456",
		"childName":     "皮皮",
		"childUsername": "pipi_petxp",
		"childPassword": "pass1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	parentTok := reg["token"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "pipi_petxp",
		"password": "pass1234",
	})
	if st != 200 {
		t.Fatalf("child login failed: %d %+v", st, kLogin)
	}
	childTok := kLogin["token"].(string)
	childID := kLogin["childId"].(string)

	// 1. 选第一只初始宠物（应从 Lv.0 一颗蛋开始）
	st, s1 := doJSON(t, ts, "POST", "/api/child/starter-pet", childTok, map[string]any{
		"speciesId": "b0",
		"date":      "2026-12-14",
	})
	if st != 200 {
		t.Fatalf("starter-pet failed: %d %+v", st, s1)
	}
	pet1 := s1["adopted_pet"].(map[string]any)
	pet1ID := pet1["id"].(string)
	if int(pet1["xp"].(float64)) != 0 || int(pet1["level"].(float64)) != 0 {
		t.Fatalf("expected starter pet to start at 0 xp / level 0, got %+v", pet1)
	}

	// 2. 第一只宠物成长到 225 XP（守护兽 Lv.5 + 25 富余成长值；单任务最高 50 分，建 5 个 45 分任务打卡）
	var lastNewLv int
	for i := 0; i < 5; i++ {
		stT, tRes := doJSON(t, ts, "POST", "/api/parent/tasks", parentTok, map[string]any{
			"label": fmt.Sprintf("高分突破测试_%d", i+1),
			"pts":   45,
			"scope": "all",
		})
		if stT != 201 {
			t.Fatalf("create task %d failed: %d %+v", i+1, stT, tRes)
		}
		taskID := tRes["id"].(string)
		st, ck1 := doJSON(t, ts, "POST", "/api/child/checkin", childTok, map[string]any{
			"taskId": taskID,
			"date":   "2026-12-14",
		})
		if st != 200 {
			t.Fatalf("checkin %d failed: %d %+v", i+1, st, ck1)
		}
		lastNewLv = int(ck1["newLv"].(float64))
	}
	if lastNewLv != 5 {
		t.Fatalf("expected pet 1 to reach level 5 guardian, got %d", lastNewLv)
	}

	// 3. 领养第二个宠物蛋，切换为当前陪伴宠物，必须从 0 XP / Lv.0（一颗蛋）开始，而不是直接守护兽
	st, ad2 := doJSON(t, ts, "POST", "/api/child/adopt", childTok, map[string]any{
		"speciesId": "b2",
		"date":      "2026-12-14",
	})
	if st != 200 {
		t.Fatalf("adopt 2nd egg failed: %d %+v", st, ad2)
	}
	pet2 := ad2["adopted_pet"].(map[string]any)
	pet2ID := pet2["id"].(string)
	if int(pet2["xp"].(float64)) != 0 || int(pet2["level"].(float64)) != 0 {
		t.Fatalf("expected newly adopted 2nd egg to start at xp=0 level=0, got %+v", pet2)
	}

	st, compRes := doJSON(t, ts, "POST", "/api/child/companion", childTok, map[string]any{
		"petId":     pet2ID,
		"speciesId": "b2",
	})
	if st != 200 {
		t.Fatalf("switch companion failed: %d %+v", st, compRes)
	}
	cAfterSwitch := compRes["state"].(map[string]any)["child"].(map[string]any)
	if int(cAfterSwitch["level"].(float64)) != 0 || int(cAfterSwitch["active_pet_xp"].(float64)) != 0 {
		t.Fatalf("expected active 2nd egg level=0 and active_pet_xp=0, got child=%+v", cAfterSwitch)
	}

	// 4. 在第2只蛋陪伴状态下再打卡 +15 XP，应从 Lv.0 进化到 Lv.1（破壳宝宝），同时第1只守护兽保持 225 XP / Lv.5
	stT2, t2Res := doJSON(t, ts, "POST", "/api/parent/tasks", parentTok, map[string]any{
		"label": "陪伴孵化打卡",
		"pts":   15,
		"scope": "all",
	})
	if stT2 != 201 {
		t.Fatalf("create task2 failed: %d %+v", stT2, t2Res)
	}
	task2ID := t2Res["id"].(string)
	st, ck2 := doJSON(t, ts, "POST", "/api/child/checkin", childTok, map[string]any{
		"taskId": task2ID,
		"date":   "2026-12-14",
	})
	if st != 200 {
		t.Fatalf("checkin 2 failed: %d %+v", st, ck2)
	}
	if int(ck2["prevLv"].(float64)) != 0 || int(ck2["newLv"].(float64)) != 1 {
		t.Fatalf("expected 2nd pet evolution 0->1, got prevLv=%v newLv=%v", ck2["prevLv"], ck2["newLv"])
	}

	st, curState := doJSON(t, ts, "GET", "/api/child/state?date=2026-12-14", childTok, nil)
	if st != 200 {
		t.Fatalf("get state failed: %d", st)
	}
	pets := curState["pets"].([]any)
	var gotP1, gotP2 map[string]any
	for _, rawP := range pets {
		pm := rawP.(map[string]any)
		if pm["id"] == pet1ID {
			gotP1 = pm
		} else if pm["id"] == pet2ID {
			gotP2 = pm
		}
	}
	if gotP1 == nil || int(gotP1["xp"].(float64)) != 225 || int(gotP1["level"].(float64)) != 5 {
		t.Fatalf("expected pet1 to stay 225 xp / level 5, got %+v", gotP1)
	}
	if gotP2 == nil || int(gotP2["xp"].(float64)) != 15 || int(gotP2["level"].(float64)) != 1 {
		t.Fatalf("expected pet2 to grow to 15 xp / level 1, got %+v", gotP2)
	}

	// 5. pet2 仍处于 15 XP 未成熟状态（哪怕累计成长值已有富余且家长再发蛋券），也不允许继续领取第 3 只新蛋
	_, _ = doJSON(t, ts, "POST", "/api/parent/grant-egg", parentTok, map[string]any{"childId": childID, "amount": 1})
	st, ad3Blocked := doJSON(t, ts, "POST", "/api/child/adopt", childTok, map[string]any{
		"speciesId": "b3",
		"date":      "2026-12-14",
	})
	if st != 400 || !strings.Contains(fmt.Sprintf("%v", ad3Blocked["error"]), "还未成熟") {
		t.Fatalf("expected 3rd egg adoption blocked while pet2 is immature, got %d %+v", st, ad3Blocked)
	}
}
