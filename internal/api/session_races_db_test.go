// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// heldBody runs then() once the handler starts to read the body, as a client
// would that keeps the body back until its account has been changed.
type heldBody struct {
	io.Reader
	once sync.Once
	then func()
}

func (b *heldBody) Read(p []byte) (int, error) {
	b.once.Do(b.then)
	return b.Reader.Read(p)
}

func addUser(t *testing.T, st *store.Store, id, role, password string) (*store.User, string) {
	t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	u := &store.User{ID: id, Username: id, Role: role, PasswordHash: string(hash)}
	if err := st.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	token := "sess-" + id
	if err := st.CreateSession(context.Background(), gateway.HashKey(token), id, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return u, token
}

// A request let in before its account was demoted and disabled must not bring
// the old role back, set a password or create anything.
func TestHeldBodyAfterDemotionDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	addUser(t, st, "usr_boss", "admin", "boss-password")
	u, token := addUser(t, st, "usr_held", "admin", "old-password")
	role, disabled := "member", true
	demote := func() {
		if err := st.UpdateUser(ctx, u.ID, store.UserChange{Role: &role, Disabled: &disabled}); err != nil {
			t.Error(err)
		}
	}
	send := func(path, body string, h http.HandlerFunc) int {
		r := httptest.NewRequest(http.MethodPost, path, &heldBody{Reader: strings.NewReader(body), then: demote})
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		w := httptest.NewRecorder()
		h(w, r)
		return w.Code
	}
	if c := send("/api/auth/password", `{"old_password":"old-password","new_password":"new-password"}`, s.user(s.changePassword)); c != http.StatusUnauthorized {
		t.Errorf("password change: %d", c)
	}
	got, err := st.GetUser(ctx, u.ID)
	if err != nil || got.Role != "member" || !got.Disabled || got.PasswordHash != u.PasswordHash {
		t.Errorf("account after the held request: %+v %v", got, err)
	}
	role, disabled = "admin", false
	demote() // an admin again
	role, disabled = "member", false
	if c := send("/api/users", `{"username":"backdoor","password":"backdoor-pw","role":"admin"}`, s.admin(s.createUser)); c != http.StatusUnauthorized {
		t.Errorf("create user: %d", c)
	}
	if _, err := st.UserByUsername(ctx, "backdoor"); err == nil {
		t.Error("account created with a role the caller no longer has")
	}
	// The store refuses it too, whatever the handler saw.
	if err := st.ChangeOwnPassword(ctx, u.ID, "stale", "x"); err != store.ErrNotFound {
		t.Errorf("stale password change: %v", err)
	}
}

// Attempts sent at once are limited like attempts sent one after another.
func TestParallelLoginAttemptsDB(t *testing.T) {
	st, s := auditDB(t)
	addUser(t, st, "usr_target", "admin", "right-password")
	try := func(password string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"usr_target","password":"`+password+`"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.login(w, r)
		return w.Code
	}
	many := func(n int, password string) (checked, refused, ok int64) {
		var wg sync.WaitGroup
		for range n {
			wg.Go(func() {
				switch try(password) {
				case http.StatusUnauthorized:
					atomic.AddInt64(&checked, 1)
				case http.StatusTooManyRequests:
					atomic.AddInt64(&refused, 1)
				case http.StatusOK:
					atomic.AddInt64(&ok, 1)
				}
			})
		}
		wg.Wait()
		return
	}
	// More users signing in at once than the limit of failures: nobody is refused.
	if _, refused, ok := many(30, "right-password"); ok != 30 {
		t.Fatalf("correct sign-ins: %d ok, %d refused", ok, refused)
	}
	if checked, refused, _ := many(60, "wrong"); checked != loginMaxFail || refused != 60-loginMaxFail {
		t.Fatalf("wrong passwords: %d checked, %d refused", checked, refused)
	}
}

func TestLoginThrottle(t *testing.T) {
	th := newLoginThrottle()
	end, ok := th.begin(context.Background(), "k", 1)
	if !ok {
		t.Fatal("first attempt refused")
	}
	// A second one waits for the first and gives up with its client.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, ok := th.begin(ctx, "k", 1); ok {
		t.Fatal("two attempts at once with one allowed")
	}
	end(false)
	end, ok = th.begin(context.Background(), "k", 1)
	if !ok {
		t.Fatal("a success was counted")
	}
	end(true)
	if _, ok := th.begin(context.Background(), "k", 1); ok {
		t.Fatal("a failure was not counted")
	}
	// Old entries are dropped without another attempt on their key.
	th.keys["k"].fails[0] = time.Now().Add(-loginWindow)
	th.sweep = time.Time{}
	if end, ok := th.begin(context.Background(), "other", 1); ok {
		end(false)
	}
	if _, kept := th.keys["k"]; kept {
		t.Fatal("expired entry kept")
	}
}
