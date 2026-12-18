// Command devcerts writes a test CA certificate, server pair and car pair into certs/.
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	"github.com/bcesur/diag/internal/devpki"
)

func main() {
	vin := flag.String("vin", "TSTCAR00000000001", "car VIN (certificate Common Name)")
	flag.Parse()
	if *vin == "" {
		log.Fatal("-vin must not be empty") // before certs/ is overwritten
	}

	const dir = "certs"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}
	ca, err := devpki.NewCA("diag test CA")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ca.pem"), ca.CertPEM(), 0o644); err != nil {
		log.Fatal(err)
	}
	srv, err := ca.IssueServer("localhost", "127.0.0.1")
	if err != nil {
		log.Fatal(err)
	}
	if err := devpki.WritePair(dir, "server", srv); err != nil {
		log.Fatal(err)
	}
	car, err := ca.IssueClient(*vin)
	if err != nil {
		log.Fatal(err)
	}
	if err := devpki.WritePair(dir, "car-"+*vin, car); err != nil {
		log.Fatal(err)
	}
}
