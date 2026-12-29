//go:build e2e

package e2e

import "testing"

func TestSmoke(t *testing.T) {
	c := newClient(t)
	c.mustGet("/health")
	a := signUpTraveller(t)
	a.mustGet("/me")
	admin := signInAdmin(t)
	admin.mustGet("/admin/kpis")
}
