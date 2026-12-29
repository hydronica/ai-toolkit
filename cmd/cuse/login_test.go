package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/hydronica/trial"
	_ "modernc.org/sqlite"
)

func TestResolveLoginBrowser(t *testing.T) {
	type input struct {
		preferred    string
		firefoxPath  string
		chromiumPath string
	}

	origFirefox := loginFindFirefox
	origChromium := loginFindChromium
	t.Cleanup(func() {
		loginFindFirefox = origFirefox
		loginFindChromium = origChromium
	})

	fn := func(in input) (loginBrowser, error) {
		loginFindFirefox = func() string { return in.firefoxPath }
		loginFindChromium = func() string { return in.chromiumPath }
		return resolveLoginBrowser(in.preferred)
	}
	cases := trial.Cases[input, loginBrowser]{
		"default prefers firefox": {
			Input: input{
				firefoxPath:  "/usr/bin/firefox",
				chromiumPath: "/usr/bin/chromium",
			},
			Expected: loginBrowser{engine: loginEngineFirefox, path: "/usr/bin/firefox"},
		},
		"default falls back to chromium": {
			Input: input{
				chromiumPath: "/usr/bin/chromium",
			},
			Expected: loginBrowser{engine: loginEngineChromium, path: "/usr/bin/chromium"},
		},
		"explicit firefox missing": {
			Input: input{
				preferred:    "firefox",
				chromiumPath: "/usr/bin/chromium",
			},
			ExpectedErr: errors.New("Firefox not found"),
		},
		"chrome alias": {
			Input: input{
				preferred:    "chrome",
				firefoxPath:  "/usr/bin/firefox",
				chromiumPath: "/usr/bin/google-chrome",
			},
			Expected: loginBrowser{engine: loginEngineChromium, path: "/usr/bin/google-chrome"},
		},
		"invalid browser": {
			Input: input{
				preferred: "safari",
			},
			ExpectedErr: errors.New(`invalid -browser value "safari" (use "firefox" or "chromium")`),
		},
		"no browsers installed": {
			Input:       input{},
			ExpectedErr: errors.New("no browser found for login (install Firefox or a Chromium-based browser)"),
		},
	}
	trial.New(fn, cases).Comparer(func(actual, expected interface{}) (bool, string) {
		got := actual.(loginBrowser)
		want := expected.(loginBrowser)
		if got == want {
			return true, ""
		}
		return false, fmt.Sprintf("got %+v want %+v", got, want)
	}).SubTest(t)
}

func TestChromiumGPUInitFlags(t *testing.T) {
	fn := func(check string) (string, error) {
		flags := chromiumGPUInitFlags()
		switch check {
		case "disable-gpu":
			if flags["disable-gpu"] != true {
				return "", errors.New("expected disable-gpu")
			}
		case "swiftshader":
			if flags["enable-unsafe-swiftshader"] != true {
				return "", errors.New("expected enable-unsafe-swiftshader for Chromium 139+")
			}
		case "angle-path":
			if flags["use-gl"] != "angle" || flags["use-angle"] != "swiftshader" {
				return "", fmt.Errorf("expected SwiftShader ANGLE path, got use-gl=%v use-angle=%v", flags["use-gl"], flags["use-angle"])
			}
		case "no-compositing":
			if flags["disable-gpu-compositing"] == true {
				return "", errors.New("disable-gpu-compositing causes red compositor artifacts")
			}
		default:
			return "", fmt.Errorf("unknown check %q", check)
		}
		return "ok", nil
	}
	cases := trial.Cases[string, string]{
		"disables gpu":                    {Input: "disable-gpu", Expected: "ok"},
		"enables swiftshader":             {Input: "swiftshader", Expected: "ok"},
		"uses swiftshader angle path":     {Input: "angle-path", Expected: "ok"},
		"rejects disable-gpu-compositing": {Input: "no-compositing", Expected: "ok"},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestWaitForLoginCookieBrowserClosed(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(ErrLoginBrowserClosed)
	_, err := waitForLoginCookie(ctx, func(context.Context) (string, error) {
		return "", nil
	}, nil)
	if !errors.Is(err, ErrLoginBrowserClosed) {
		t.Fatalf("got %v want ErrLoginBrowserClosed", err)
	}
}

func TestFirefoxSessionIgnoresLauncherExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell script")
	}

	script := filepath.Join(t.TempDir(), "fake-firefox.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	session, err := newFirefoxSession(context.Background(), script, nil)
	if err != nil {
		t.Fatalf("newFirefoxSession: %v", err)
	}
	defer session.Close()

	deadline := time.Now().Add(time.Second)
	for session.ctx.Err() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if session.ctx.Err() != nil {
		t.Fatalf("context cancelled on launcher exit: %v", context.Cause(session.ctx))
	}
}

// TestFirefoxSessionUsesExistingLogin covers an already logged-in Firefox
// profile: WaitForCookie must return the existing token instead of hanging
// until timeout waiting for it to change.
func TestFirefoxSessionUsesExistingLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell script and HOME profile layouts")
	}

	home := t.TempDir()
	var base, ini string
	switch runtime.GOOS {
	case "darwin":
		base = filepath.Join(home, "Library", "Application Support", "Firefox")
		ini = "[Profile0]\nName=default\nIsRelative=1\nPath=Profiles/test.default\nDefault=1\n"
	default:
		base = filepath.Join(home, ".mozilla", "firefox")
		ini = "[Profile0]\nName=default\nIsRelative=1\nPath=profiles/test.default\nDefault=1\n"
	}
	profileRel := "Profiles/test.default"
	if runtime.GOOS != "darwin" {
		profileRel = "profiles/test.default"
	}
	profileDir := filepath.Join(base, profileRel)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "profiles.ini"), []byte(ini), 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(profileDir, "cookies.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE moz_cookies (
		id INTEGER PRIMARY KEY,
		name TEXT,
		value TEXT,
		host TEXT,
		path TEXT
	)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO moz_cookies (name, value, host, path) VALUES (?, ?, ?, ?)`,
		cookieName, "existing-session-token", "cursor.com", "/",
	); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	script := filepath.Join(t.TempDir(), "fake-firefox.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// The token saved in .env already failed auth; the Firefox token differs.
	session, err := newFirefoxSession(ctx, script, []string{"expired-env-token"})
	if err != nil {
		t.Fatalf("newFirefoxSession: %v", err)
	}
	defer session.Close()

	got, err := session.WaitForCookie()
	if err != nil {
		t.Fatalf("WaitForCookie: %v", err)
	}
	if got != "existing-session-token" {
		t.Fatalf("WaitForCookie() = %q, want existing-session-token", got)
	}
}

// writeFirefoxProfileCookie creates a minimal Firefox profile under home
// holding token as the WorkosCursorSessionToken cookie (no cookie row when
// token is empty).
func writeFirefoxProfileCookie(home, token string) error {
	var base, ini string
	switch runtime.GOOS {
	case "darwin":
		base = filepath.Join(home, "Library", "Application Support", "Firefox")
		ini = "[Profile0]\nName=default\nIsRelative=1\nPath=Profiles/test.default\nDefault=1\n"
	default:
		base = filepath.Join(home, ".mozilla", "firefox")
		ini = "[Profile0]\nName=default\nIsRelative=1\nPath=profiles/test.default\nDefault=1\n"
	}
	profileRel := "Profiles/test.default"
	if runtime.GOOS != "darwin" {
		profileRel = "profiles/test.default"
	}
	profileDir := filepath.Join(base, profileRel)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(base, "profiles.ini"), []byte(ini), 0o600); err != nil {
		return err
	}
	if token == "" {
		return nil
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(profileDir, "cookies.sqlite")))
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE moz_cookies (
		id INTEGER PRIMARY KEY,
		name TEXT,
		value TEXT,
		host TEXT,
		path TEXT
	)`); err != nil {
		return err
	}
	_, err = db.Exec(
		`INSERT INTO moz_cookies (name, value, host, path) VALUES (?, ?, ?, ?)`,
		cookieName, token, ".cursor.com", "/",
	)
	return err
}

func TestHarvestStoredFirefoxCookie(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses HOME profile layouts")
	}
	jwt := func(exp int64) string {
		enc := base64.RawURLEncoding
		header := enc.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
		payload := enc.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp)))
		return header + "." + payload + ".sig"
	}
	type input struct {
		token  string
		reject []string
	}
	fn := func(in input) (string, error) {
		home, err := os.MkdirTemp("", "cuse-home-*")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(home)
		if err := writeFirefoxProfileCookie(home, in.token); err != nil {
			return "", err
		}

		prevHome, hadHome := os.LookupEnv("HOME")
		if err := os.Setenv("HOME", home); err != nil {
			return "", err
		}
		defer func() {
			if hadHome {
				_ = os.Setenv("HOME", prevHome)
			} else {
				_ = os.Unsetenv("HOME")
			}
		}()
		return harvestStoredFirefoxCookie(in.reject), nil
	}
	cases := trial.Cases[input, string]{
		"returns stored token": {
			Input:    input{token: "stored-token"},
			Expected: "stored-token",
		},
		"skips rejected token": {
			Input:    input{token: "stored-token", reject: []string{"stored-token"}},
			Expected: "",
		},
		"skips expired JWT": {
			Input:    input{token: "user123%3A" + jwt(time.Now().Add(-time.Hour).Unix())},
			Expected: "",
		},
		"no stored cookie": {
			Input:    input{},
			Expected: "",
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestLoginAndValidateCookieUsesStoredFirefoxToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses HOME profile layouts")
	}
	home := t.TempDir()
	if err := writeFirefoxProfileCookie(home, "stored-token"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	envPath := filepath.Join(t.TempDir(), ".env")
	validate := func(_ context.Context, cookie string) (*UsageResult, error) {
		if cookie != "stored-token" {
			t.Errorf("validate cookie = %q, want stored-token", cookie)
			return nil, ErrAuthFailed
		}
		return &UsageResult{}, nil
	}
	cookie, result, err := loginAndValidateCookie(context.Background(), "", validate, envPath, nil)
	if err != nil {
		t.Fatalf("loginAndValidateCookie: %v", err)
	}
	if cookie != "stored-token" || result == nil {
		t.Fatalf("cookie/result = %q/%v, want stored-token/non-nil", cookie, result)
	}
	saved, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("reading saved env: %v", err)
	}
	if !strings.Contains(string(saved), "stored-token") {
		t.Fatalf("saved env = %q, want stored token", saved)
	}

	// An expired stored token is not harvested; login falls back to the
	// browser, which fails here because no Firefox is installed.
	home2 := t.TempDir()
	enc := base64.RawURLEncoding
	payload := enc.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, time.Now().Add(-time.Hour).Unix())))
	expired := enc.EncodeToString([]byte(`{"alg":"none"}`)) + "." + payload + ".sig"
	if err := writeFirefoxProfileCookie(home2, expired); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home2)
	origFindFirefox := loginFindFirefox
	defer func() { loginFindFirefox = origFindFirefox }()
	loginFindFirefox = func() string { return "" }

	envPath2 := filepath.Join(t.TempDir(), ".env")
	if _, _, err := loginAndValidateCookie(context.Background(), "firefox", validate, envPath2, nil); err == nil || !strings.Contains(err.Error(), "Firefox not found") {
		t.Fatalf("expired stored token: got %v, want Firefox not found fallback error", err)
	}
	if _, err := os.Stat(envPath2); !os.IsNotExist(err) {
		t.Fatalf("env file must not be created for a rejected login, stat err = %v", err)
	}
}

func TestWaitForLoginCookieIgnoresStale(t *testing.T) {
	stale := "old-session-token"
	calls := 0
	ctx := context.Background()
	got, err := waitForLoginCookie(ctx, func(context.Context) (string, error) {
		calls++
		if calls < 2 {
			return stale, nil
		}
		return "fresh-session-token", nil
	}, []string{stale})
	if err != nil {
		t.Fatalf("waitForLoginCookie: %v", err)
	}
	if got != "fresh-session-token" {
		t.Fatalf("got %q want fresh-session-token", got)
	}
	if calls != 2 {
		t.Fatalf("readCookie calls = %d want 2", calls)
	}

	// An expired JWT from the browser profile is stale even when it is not
	// on the reject list: the dashboard visit must rotate it first.
	jwt := func(exp int64) string {
		enc := base64.RawURLEncoding
		header := enc.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
		payload := enc.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp)))
		return header + "." + payload + ".sig"
	}
	expired := "user123%3A" + jwt(time.Now().Add(-time.Hour).Unix())
	freshJWT := jwt(time.Now().Add(time.Hour).Unix())
	calls = 0
	got, err = waitForLoginCookie(ctx, func(context.Context) (string, error) {
		calls++
		if calls < 2 {
			return expired, nil
		}
		return freshJWT, nil
	}, nil)
	if err != nil {
		t.Fatalf("waitForLoginCookie expired JWT: %v", err)
	}
	if got != freshJWT {
		t.Fatalf("got %q want fresh JWT", got)
	}
	if calls != 2 {
		t.Fatalf("readCookie calls = %d want 2", calls)
	}
}

func TestAppendRejectCookie(t *testing.T) {
	fn := func(in struct {
		reject []string
		cookie string
	}) ([]string, error) {
		return appendRejectCookie(in.reject, in.cookie), nil
	}
	cases := trial.Cases[struct {
		reject []string
		cookie string
	}, []string]{
		"adds token without prefix": {
			Input: struct {
				reject []string
				cookie string
			}{
				cookie: "WorkosCursorSessionToken=abc123",
			},
			Expected: []string{"abc123"},
		},
		"deduplicates": {
			Input: struct {
				reject []string
				cookie string
			}{
				reject: []string{"abc123"},
				cookie: "abc123",
			},
			Expected: []string{"abc123"},
		},
		"skips empty": {
			Input: struct {
				reject []string
				cookie string
			}{
				reject: []string{"keep"},
				cookie: "",
			},
			Expected: []string{"keep"},
		},
	}
	trial.New(fn, cases).SubTest(t)
}

func TestIsChromiumSessionLost(t *testing.T) {
	if !isChromiumSessionLost(chromedp.ErrChannelClosed) {
		t.Fatal("expected channel closed to count as session lost")
	}
	if isChromiumSessionLost(nil) {
		t.Fatal("nil error should not count as session lost")
	}
}

// TestHelperBlockUntilKilled is invoked as a subprocess by TestLoginSessionClose.
func TestHelperBlockUntilKilled(t *testing.T) {
	if os.Getenv("CUSE_LOGIN_TEST_HELPER") != "block" {
		t.Skip("helper subprocess only")
	}
	select {}
}

func TestLoginSessionClose(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperBlockUntilKilled$")
	cmd.Env = append(os.Environ(), "CUSE_LOGIN_TEST_HELPER=block")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	loginCtx, cancel := context.WithCancelCause(context.Background())
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = cmd.Wait()
		cancel(ErrLoginBrowserClosed)
	}()

	var shutdown sync.Once
	session := &loginSession{
		ctx: loginCtx,
		closeFn: func() {
			shutdown.Do(func() {
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				<-exited
			})
		},
		readCookie: func(context.Context) (string, error) { return "", nil },
	}

	session.Close()

	select {
	case <-loginCtx.Done():
		if !errors.Is(context.Cause(loginCtx), ErrLoginBrowserClosed) {
			t.Fatalf("cause: %v", context.Cause(loginCtx))
		}
	case <-time.After(time.Second):
		t.Fatal("timeout waiting for session to end")
	}
}
