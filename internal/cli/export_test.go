package cli

// SetLoginBrowserOpener replaces what the login command opens the browser
// with, for a test of another package, and returns a function that puts the
// real one back.
func SetLoginBrowserOpener(open func(authURL string) error) (restore func()) {
	saved := loginBrowserOpener
	loginBrowserOpener = open
	return func() { loginBrowserOpener = saved }
}
