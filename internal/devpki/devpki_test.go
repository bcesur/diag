package devpki

import (
	"crypto/x509"
	"testing"
)

func mustLeaf(t *testing.T, der []byte) *x509.Certificate {
	t.Helper()
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func TestClientCertCarriesVINAndVerifies(t *testing.T) {
	ca, err := NewCA("diag test CA")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ca.IssueClient("TSTCAR00000000001")
	if err != nil {
		t.Fatal(err)
	}
	leaf := mustLeaf(t, c.Certificate[0])
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: ca.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if leaf.Subject.CommonName != "TSTCAR00000000001" {
		t.Fatalf("CN = %q", leaf.Subject.CommonName)
	}
}

func TestServerCertCoversLocalhost(t *testing.T) {
	ca, err := NewCA("diag test CA")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ca.IssueServer("localhost", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	leaf := mustLeaf(t, c.Certificate[0])
	for _, name := range []string{"localhost", "127.0.0.1"} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: ca.Pool(), DNSName: name, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
			t.Fatalf("verify %s: %v", name, err)
		}
	}
}

func TestCertFromAnotherCAFails(t *testing.T) {
	ca, _ := NewCA("diag test CA")
	other, err := NewCA("other")
	if err != nil {
		t.Fatal(err)
	}
	c, err := other.IssueClient("TSTCAR00000000001")
	if err != nil {
		t.Fatal(err)
	}
	leaf := mustLeaf(t, c.Certificate[0])
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: ca.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err == nil {
		t.Fatal("expected verification error")
	}
}
