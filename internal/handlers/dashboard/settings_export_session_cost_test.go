package dashboard

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"9router/proxy/internal/auth"
)

// The backup download verified the password header before the session cookie.
// The header path ends in a bcrypt comparison, and bcrypt at the default cost
// is deliberately slow - around 57ms of CPU on the machine this was measured
// on. So every download paid that cost even when the request already carried
// a valid session cookie, which is the normal case for the dashboard.
//
// A correct password returns from the comparison early, so it does not show
// the cost. The cost shows on a FAILED comparison, and that is what the old
// ordering paid on every single download: the header was checked first, and a
// header that is absent or wrong still runs the comparison before the session
// cookie is ever looked at.
//
// So the baseline here is the cost of the export with a wrong header, and the
// session path has to be clearly cheaper than that.
func TestExportDatabase_SessionDoesNotPayTheBcryptCost(t *testing.T) {
	authTestEnv(t)
	auth.ResetLoginLimiter()
	repo, cleanup := setupSettingsTestDB(t)
	defer cleanup()
	h := NewDashboardHandler(repo)

	// A default-cost hash, so the comparison really costs something. The
	// password is one the caller does not know, so the header path can only
	// get past the comparison by failing it - which is the expensive case.
	hash, err := bcrypt.GenerateFromPassword([]byte("correct-horse"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	if err := repo.UpdateSettingsRaw(map[string]any{"password": string(hash)}); err != nil {
		t.Fatalf("store password: %v", err)
	}
	login := postLogin(t, h, "correct-horse")
	if login.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", login.Code, login.Body.String())
	}
	session := login.Result().Cookies()

	// The baseline: the export with a wrong password header AND the session
	// cookie. The header is compared against the stored hash, the comparison
	// fails, and only then does the old ordering fall through to the session
	// check - so this is what a download cost while the bcrypt comparison ran
	// before the session was ever looked at.
	headerReq := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	headerReq.Header.Set(passwordHeader, "wrong-password")
	for _, c := range session {
		headerReq.AddCookie(c)
	}
	headerStart := time.Now()
	headerRec := httptest.NewRecorder()
	h.HandleExportDatabase(headerRec, headerReq)
	headerCost := time.Since(headerStart)
	if headerRec.Code != http.StatusOK {
		t.Fatalf("the session cookie must still authorize the export, got %d", headerRec.Code)
	}

	// The session path. It must be far cheaper than the bcrypt comparison,
	// because it never runs one.
	sessionReq := httptest.NewRequest(http.MethodGet, "/api/settings/database", nil)
	for _, c := range session {
		sessionReq.AddCookie(c)
	}
	sessionStart := time.Now()
	sessionRec := httptest.NewRecorder()
	h.HandleExportDatabase(sessionRec, sessionReq)
	sessionCost := time.Since(sessionStart)
	if sessionRec.Code != http.StatusOK {
		t.Fatalf("a session must authorize the export, got %d", sessionRec.Code)
	}

	// The bcrypt comparison is what separates the two paths, so the session
	// path has to be the cheaper one by a clear margin. Half the bcrypt cost
	// is a wide enough gap to survive a loaded CI box and still fail if the
	// ordering regresses.
	if sessionCost > headerCost/2 {
		t.Errorf("the session path must not pay the bcrypt cost: session took %s, a failing password comparison took %s",
			sessionCost, headerCost)
	}
}
