// Command car runs a simulated car with an owner console on stdin.
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bcesur/diag/internal/car"
)

type screen struct{}

func (screen) ShowCode(code string, expires time.Time) {
	fmt.Printf("Code: %s (valid until %s)\n", code, expires.Local().Format("15:04"))
}
func (screen) ShowConnected(tech string) { fmt.Printf("Connected: %s\n", tech) }
func (screen) ShowEnded(reason string)   { fmt.Printf("Session ended: %s\n", reason) }

func main() {
	vin := flag.String("vin", "TSTCAR00000000001", "vehicle identification number")
	url := flag.String("url", "wss://localhost:8443/car", "session service car URL")
	certs := flag.String("certs", "certs", "directory with ca.pem and car-<VIN>.pem")
	flag.Parse()

	cert, err := tls.LoadX509KeyPair(filepath.Join(*certs, "car-"+*vin+".pem"), filepath.Join(*certs, "car-"+*vin+"-key.pem"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "car certificate:", err)
		os.Exit(1)
	}
	caPEM, err := os.ReadFile(filepath.Join(*certs, "ca.pem"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "CA certificate:", err)
		os.Exit(1)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		fmt.Fprintln(os.Stderr, "CA certificate: no PEM certificate in ca.pem")
		os.Exit(1)
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{cert}}

	c := car.Car{VIN: *vin, Gear: "P", BatteryVolts: 12.4, Fixture: car.DefaultFixture(), Engine: car.NewEngineSim()}
	// The console and the session goroutine share only running (under mu) and owner.
	var mu sync.Mutex
	running := false
	owner := make(chan car.OwnerAction, 1)
	send := func(a car.OwnerAction) {
		select {
		case owner <- a:
		default:
		}
	}
	isRunning := func() bool { mu.Lock(); defer mu.Unlock(); return running }

	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "start":
			mu.Lock()
			if running {
				mu.Unlock()
				fmt.Println("A session is already running")
				continue
			}
			running = true
			mu.Unlock()
			for len(owner) > 0 { // drop a stale action from the previous session
				<-owner
			}
			cp := c
			go func() {
				_, err := car.RunSession(context.Background(), *url, tlsCfg, &cp, owner, screen{})
				if err != nil {
					fmt.Printf("Session failed: %v\n", err)
				}
				mu.Lock()
				running = false
				mu.Unlock()
			}()
		case "end":
			if isRunning() {
				send(car.ActionEnd)
			}
		case "drive":
			c.Gear = "D"
			if isRunning() {
				send(car.ActionLeavePark)
			}
		case "park":
			c.Gear = "P"
		case "battery":
			v, err := strconv.ParseFloat(strings.Join(f[1:], ""), 64)
			if len(f) != 2 || err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 20 {
				fmt.Println("Usage: battery <volts> (0-20)")
			} else if isRunning() {
				fmt.Println("Cannot change the battery during a session")
			} else {
				c.BatteryVolts = v
				for _, comp := range c.Fixture {
					for i := range comp.Data {
						if comp.ID == "battery" && comp.Data[i].ID == "voltage" {
							comp.Data[i].Value = v
						}
					}
				}
			}
		case "misfire":
			if len(f) == 2 && f[1] == "clear" {
				c.Engine.ClearMisfires()
				fmt.Println("Misfires cleared (all cylinders healthy)")
			} else if len(f) == 3 && (f[2] == "on" || f[2] == "off") {
				cyl, err := strconv.Atoi(f[1])
				if err != nil || c.Engine.SetMisfire(cyl, f[2] == "on") != nil {
					fmt.Println("Usage: misfire <1-4> on|off | misfire clear")
				} else {
					fmt.Printf("Cylinder %d misfire %s (active: %v)\n", cyl, f[2], c.Engine.FaultyCylinders())
				}
			} else {
				fmt.Println("Usage: misfire <1-4> on|off | misfire clear")
			}
		case "status":
			faulty := c.Engine.FaultyCylinders()
			fmt.Printf("Gear %s, battery %.1f V, session running: %t, misfire cylinders: %v\n", c.Gear, c.BatteryVolts, isRunning(), faulty)
		case "quit":
			return
		default:
			fmt.Println("Commands: start, end, drive, park, battery <volts>, misfire <1-4> on|off, misfire clear, status, quit")
		}
	}
}
