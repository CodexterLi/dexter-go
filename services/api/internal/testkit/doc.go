// Package testkit holds in-memory implementations of the domain's ports for
// the tests of the layers above them: a user repository, a session store and
// a challenge store that behave like the real ones, on the test's clock, so
// expiry can be exercised with testing/synctest.
//
// Only what two or more test packages need lives here; a fake used by one
// package stays in that package's tests. Nothing outside tests imports it.
package testkit
