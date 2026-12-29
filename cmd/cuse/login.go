package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

var ErrLoginBrowserClosed = errors.New("login browser closed")

var (
	loginFindFirefox  = findFirefoxBrowser
	loginFindChromium = findChromiumBrowser
)

type loginEngine string

const (
	loginEngineFirefox  loginEngine = "firefox"
	loginEngineChromium loginEngine = "chromium"
)

type loginBrowser struct {
	engine loginEngine
	path   string
}

type browserChoice struct {
	engine loginEngine
	label  string
}

var loginBrowserOrder = []browserChoice{
	{loginEngineFirefox, "Firefox"},
	{loginEngineChromium, "Chromium-based browser"},
}

const (
	loginURL     = "https://cursor.com/dashboard"
	cookieName   = "WorkosCursorSessionToken"
	loginTimeout = 3 * time.Minute
	pollInterval = time.Second
)

// loginSession owns a dedicated browser opened for cursor.com login.
// Call WaitForCookie, persist the cookie, then Close.
type loginSession struct {
	ctx           context.Context
	cancel        context.CancelCauseFunc
	closeOnce     sync.Once
	closeFn       func()
	readCookie    func(context.Context) (string, error)
	rejectCookies []string
}

// Close shuts down the browser instance this session opened.
func (s *loginSession) Close() {
	s.closeOnce.Do(func() {
		if s.closeFn != nil {
			s.closeFn()
		}
	})
}

// WaitForCookie polls until WorkosCursorSessionToken appears or the session ends.
// Cookies in rejectCookies (tokens that already failed auth) are ignored so a
// known-bad token does not end login before sign-in completes.
func (s *loginSession) WaitForCookie() (string, error) {
	return waitForLoginCookie(s.ctx, s.readCookie, s.rejectCookies)
}

// harvestStoredFirefoxCookie returns the Firefox profile's current session
// token when it is neither rejected nor expired, without opening a browser.
// The browser session rotates its token on page loads, so a profile token
// harvested here is often fresher than the snapshot saved in .env. It
// returns "" when no usable token is stored (no Firefox profile, or only a
// stale one); callers fall back to interactive browser login. Chromium
// profile cookies are encrypted at rest, so they cannot be harvested
// without launching the browser.
func harvestStoredFirefoxCookie(rejectCookies []string) string {
	cookiesPath, err := firefoxCookiesPath()
	if err != nil {
		return ""
	}
	cookie, err := readFirefoxCookie(cookiesPath)
	if err != nil || isRejectedLoginCookie(cookie, rejectCookies) {
		return ""
	}
	return cookie
}

// loginAndValidateCookie obtains a Cursor session token, validates it with
// validate, and only then persists it to envPath. It first tries the token
// already stored in the Firefox profile (no browser window); if that token
// is missing or rejected it falls back to interactive browser login,
// retrying once with a fresh sign-in when Cursor rejects a harvested
// token. A token Cursor rejects is never saved. validate is fetchUsage in
// production. Both the bare `cuse` flow and `ensureCookie` use this helper
// so the two flows cannot diverge again.
func loginAndValidateCookie(ctx context.Context, browser string, validate func(context.Context, string) (*UsageResult, error), envPath string, rejectCookies []string) (string, *UsageResult, error) {
	saveCookie := func(cookie string) {
		if err := writeEnvKey(envPath, "CURSOR_COOKIE", cookie); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not save cookie to %s: %v\n", envPath, err)
		} else {
			fmt.Printf("Cookie saved to %s\n", envPath)
		}
	}

	if harvested := harvestStoredFirefoxCookie(rejectCookies); harvested != "" {
		result, err := validate(ctx, harvested)
		if err == nil {
			saveCookie(harvested)
			return harvested, result, nil
		}
		if !errors.Is(err, ErrAuthFailed) {
			saveCookie(harvested)
			return harvested, nil, fmt.Errorf("fetching usage after login: %w", err)
		}
		rejectCookies = appendRejectCookie(rejectCookies, harvested)
	}

	for attempt := 1; ; attempt++ {
		session, err := runLogin(ctx, browser, rejectCookies)
		if err != nil {
			return "", nil, fmt.Errorf("login: %w", err)
		}

		rawCookie, err := session.WaitForCookie()
		session.Close()
		if err != nil {
			if errors.Is(err, ErrLoginBrowserClosed) {
				return "", nil, fmt.Errorf("login cancelled: browser was closed before sign-in completes")
			}
			return "", nil, fmt.Errorf("login: %w", err)
		}

		result, err := validate(ctx, rawCookie)
		if err != nil && errors.Is(err, ErrAuthFailed) {
			rejectCookies = appendRejectCookie(rejectCookies, rawCookie)
			if attempt >= maxLoginAttempts {
				return "", nil, fmt.Errorf("login: Cursor rejected the sign-in token; it was not saved. Log out and back in at cursor.com, then run cuse again: %w", err)
			}
			fmt.Fprintln(os.Stderr, "Cursor rejected that sign-in token — opening the browser again; log out and back in at cursor.com to get a fresh token...")
			continue
		}

		// Persist only a token that passed validation, or one whose failure
		// was not auth (e.g. network), so a transient error does not force
		// another browser login. Auth failures never reach this save.
		saveCookie(rawCookie)
		if err != nil {
			return rawCookie, nil, fmt.Errorf("fetching usage after login: %w", err)
		}
		return rawCookie, result, nil
	}
}

// runLogin opens the system browser for cursor.com login and returns a session.
// The caller's context should carry cancellation (e.g. Ctrl-C).
//
// preferred is the -browser flag value ("firefox" or "chromium"/"chrome").
// When empty, Firefox is used if installed, otherwise Chromium, otherwise error.
// rejectCookies lists session tokens to ignore (for example a cookie that already failed auth).
func runLogin(ctx context.Context, preferred string, rejectCookies []string) (*loginSession, error) {
	browser, err := resolveLoginBrowser(preferred)
	if err != nil {
		return nil, err
	}

	label := "Firefox"
	if browser.engine == loginEngineChromium {
		label = strings.TrimSuffix(filepath.Base(browser.path), ".exe")
		if label == "" {
			label = "Chromium"
		}
	}
	fmt.Printf("Opening %s — please log in at cursor.com...\n", label)

	switch browser.engine {
	case loginEngineFirefox:
		return newFirefoxSession(ctx, browser.path, rejectCookies)
	case loginEngineChromium:
		return newChromiumSession(ctx, browser.path, rejectCookies)
	default:
		return nil, fmt.Errorf("unsupported login browser %q", browser.engine)
	}
}

func resolveLoginBrowser(preferred string) (loginBrowser, error) {
	preferred = strings.ToLower(strings.TrimSpace(preferred))
	if preferred == "chrome" {
		preferred = string(loginEngineChromium)
	}

	for _, choice := range loginBrowserOrder {
		if preferred != "" && preferred != string(choice.engine) {
			continue
		}
		var path string
		switch choice.engine {
		case loginEngineFirefox:
			path = loginFindFirefox()
		case loginEngineChromium:
			path = loginFindChromium()
		}
		if path == "" {
			if preferred != "" {
				return loginBrowser{}, fmt.Errorf("%s not found", choice.label)
			}
			continue
		}
		return loginBrowser{engine: choice.engine, path: path}, nil
	}
	if preferred != "" {
		return loginBrowser{}, fmt.Errorf(`invalid -browser value %q (use "firefox" or "chromium")`, preferred)
	}
	return loginBrowser{}, fmt.Errorf("no browser found for login (install Firefox or a Chromium-based browser)")
}

func newFirefoxSession(parent context.Context, firefoxPath string, rejectCookies []string) (*loginSession, error) {
	loginCtx, cancel := context.WithCancelCause(parent)

	cmd, err := openFirefox(firefoxPath, loginURL)
	if err != nil {
		cancel(err)
		return nil, fmt.Errorf("opening browser: %w", err)
	}

	// Firefox reads cookies from the user's existing profile, so a token that
	// is already present completes login on the first poll unless it is in
	// rejectCookies (already failed auth). Rejecting the existing token would
	// hang when the user is already logged in and the dashboard visit does not
	// rotate the cookie.

	// The launcher process often exits immediately after spawning the real browser
	// (common on macOS). Do not treat launcher exit as the user closing the window;
	// login completes when an unrejected cookie appears, times out, or the user presses Ctrl-C.
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = cmd.Wait()
	}()

	var shutdown sync.Once
	closeFn := func() {
		shutdown.Do(func() {
			quitFirefoxLogin(cmd)
			<-exited
		})
	}

	return &loginSession{
		ctx:           loginCtx,
		cancel:        cancel,
		closeFn:       closeFn,
		rejectCookies: rejectCookies,
		readCookie: func(context.Context) (string, error) {
			cookiesPath, err := firefoxCookiesPath()
			if err != nil {
				return "", nil
			}
			cookie, err := readFirefoxCookie(cookiesPath)
			if err != nil {
				return "", fmt.Errorf("reading cookies: %w", err)
			}
			return cookie, nil
		},
	}, nil
}

func newChromiumSession(parent context.Context, browserPath string, rejectCookies []string) (*loginSession, error) {
	loginCtx, cancel := context.WithCancelCause(parent)

	// Build allocator options from scratch rather than inheriting
	// DefaultExecAllocatorOptions, which enables headless mode and
	// --enable-automation (sites like cursor.com may treat that as a bot).
	opts := chromiumLoginAllocatorOptions(browserPath)
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(loginCtx, opts...)
	taskCtx, cancelTask := chromedp.NewContext(allocCtx)

	var shutdown sync.Once
	closeFn := func() {
		shutdown.Do(func() {
			cancelTask()
			cancelAlloc()
		})
	}

	if err := chromedp.Run(taskCtx, chromedp.Navigate(loginURL)); err != nil {
		closeFn()
		cancel(err)
		return nil, fmt.Errorf("opening browser: %w", err)
	}

	// chromedp allocates the browser on the first Run; wiring earlier is a no-op
	// because FromContext().Browser is still nil.
	wireChromiumCloseSignals(taskCtx, cancel)

	return &loginSession{
		ctx:           loginCtx,
		cancel:        cancel,
		closeFn:       closeFn,
		rejectCookies: rejectCookies,
		readCookie: func(context.Context) (string, error) {
			cookie, err := extractChromiumCookie(taskCtx)
			if err != nil && isChromiumSessionLost(err) {
				return "", ErrLoginBrowserClosed
			}
			return cookie, err
		},
	}, nil
}

func waitForLoginCookie(ctx context.Context, readCookie func(context.Context) (string, error), rejectCookies []string) (string, error) {
	deadline := time.Now().Add(loginTimeout)
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		if err := ctx.Err(); err != nil {
			return "", loginContextErr(ctx)
		}

		cookie, err := readCookie(ctx)
		if errors.Is(err, ErrLoginBrowserClosed) {
			return "", err
		}
		if err != nil {
			return "", err
		}
		if cookie != "" && !isRejectedLoginCookie(cookie, rejectCookies) {
			return cookie, nil
		}

		if time.Now().After(deadline) {
			break
		}

		select {
		case <-ctx.Done():
			return "", loginContextErr(ctx)
		case <-ticker.C:
		}
	}

	return "", fmt.Errorf("timed out after %s waiting for login", loginTimeout)
}

func loginContextErr(ctx context.Context) error {
	if cause := context.Cause(ctx); errors.Is(cause, ErrLoginBrowserClosed) {
		return ErrLoginBrowserClosed
	}
	return ctx.Err()
}

func wireChromiumCloseSignals(taskCtx context.Context, cancel context.CancelCauseFunc) {
	c := chromedp.FromContext(taskCtx)
	if c == nil || c.Browser == nil {
		return
	}

	var (
		loginTargetID  target.ID
		loginSessionID target.SessionID
		signalOnce     sync.Once
	)
	if c.Target != nil {
		loginTargetID = c.Target.TargetID
		loginSessionID = c.Target.SessionID
	}

	signalClosed := func() {
		signalOnce.Do(func() { cancel(ErrLoginBrowserClosed) })
	}

	go func() {
		<-c.Browser.LostConnection
		signalClosed()
	}()

	go func() {
		<-taskCtx.Done()
		signalClosed()
	}()

	chromedp.ListenBrowser(taskCtx, func(ev any) {
		switch ev := ev.(type) {
		case *target.EventTargetDestroyed:
			if loginTargetID != "" && ev.TargetID == loginTargetID {
				signalClosed()
			}
		case *target.EventDetachedFromTarget:
			if loginSessionID != "" && ev.SessionID == loginSessionID {
				signalClosed()
			}
		}
	})
}

func isChromiumSessionLost(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, chromedp.ErrChannelClosed) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "target closed") ||
		strings.Contains(msg, "connection closed") ||
		strings.Contains(msg, "websocket") ||
		strings.Contains(msg, "not attached") ||
		strings.Contains(msg, "browser has gone")
}

// extractChromiumCookie reads WorkosCursorSessionToken from a CDP browser.
// Returns an empty string when the cookie is not yet present.
func extractChromiumCookie(ctx context.Context) (string, error) {
	var cookies []*network.Cookie
	err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		var innerErr error
		cookies, innerErr = network.GetCookies().Do(ctx)
		return innerErr
	}))
	if err != nil {
		return "", err
	}
	for _, c := range cookies {
		if c.Name == cookieName && c.Value != "" {
			return c.Value, nil
		}
	}
	return "", nil
}

// chromiumLoginAllocatorOptions returns chromedp options for a visible login
// window. GPU flags are applied separately; other flags are limited to skipping
// first-run prompts and selecting the browser executable.
func chromiumLoginAllocatorOptions(browserPath string) []chromedp.ExecAllocatorOption {
	flags := chromiumGPUInitFlags()
	opts := make([]chromedp.ExecAllocatorOption, 0, len(flags)+5)
	for name, value := range flags {
		opts = append(opts, chromedp.Flag(name, value))
	}
	opts = append(opts,
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.Flag("headless", false),
		chromedp.ExecPath(browserPath),
	)
	if runtime.GOOS == "linux" {
		opts = append(opts,
			chromedp.Flag("no-sandbox", true),
			chromedp.Flag("disable-setuid-sandbox", true),
		)
	}
	return opts
}

// chromiumGPUInitFlags returns Chrome flags that disable hardware acceleration
// while keeping the compositor on a working SwiftShader/ANGLE software path.
// Do not set disable-gpu-compositing: it forces a broken software compositor
// that shows red damage rectangles on some GPUs (common on Brave/Chromium 152).
func chromiumGPUInitFlags() map[string]any {
	flags := map[string]any{
		"disable-gpu":               true,
		"enable-unsafe-swiftshader": true,
		"use-gl":                    "angle",
		"use-angle":                 "swiftshader",
		"disable-dev-shm-usage":     true,
	}
	switch runtime.GOOS {
	case "windows":
		flags["disable-direct-composition"] = true
	case "darwin":
		flags["disable-features"] = "Vulkan"
	}
	return flags
}

// cookieTokenValue returns the raw session token without the cookie name prefix.
func cookieTokenValue(v string) string {
	v = strings.TrimSpace(v)
	v = strings.Trim(v, "\r")
	return strings.TrimPrefix(v, "WorkosCursorSessionToken=")
}

func appendRejectCookie(reject []string, cookie string) []string {
	token := cookieTokenValue(cookie)
	if token == "" {
		return reject
	}
	for _, existing := range reject {
		if existing == token {
			return reject
		}
	}
	return append(reject, token)
}

func isRejectedLoginCookie(value string, reject []string) bool {
	token := cookieTokenValue(value)
	if token == "" {
		return true
	}
	for _, r := range reject {
		if r == token {
			return true
		}
	}
	return sessionTokenExpired(token)
}

// sessionTokenExpired reports whether token is a JWT whose exp claim is in
// the past. The WorkOS session JWT lives about an hour; a copy harvested
// from the browser profile after that hour cannot authenticate even though
// the browser session itself may still be alive (the next page load
// rotates it). Non-JWT values return false and let the server decide.
func sessionTokenExpired(token string) bool {
	if unescaped, err := url.PathUnescape(token); err == nil {
		token = unescaped
	}
	for _, part := range strings.Split(token, ":") {
		segments := strings.Split(part, ".")
		if len(segments) != 3 {
			continue
		}
		payload, err := base64.RawURLEncoding.DecodeString(segments[1])
		if err != nil {
			payload, err = base64.URLEncoding.DecodeString(segments[1])
			if err != nil {
				continue
			}
		}
		var claims struct {
			Exp int64 `json:"exp"`
		}
		if err := json.Unmarshal(payload, &claims); err != nil {
			continue
		}
		if claims.Exp > 0 {
			return claims.Exp <= time.Now().Unix()
		}
	}
	return false
}
