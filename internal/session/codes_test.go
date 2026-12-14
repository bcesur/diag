package session

import (
	"regexp"
	"testing"
	"time"
)

const testVIN = "TSTCAR00000000001"

func newBook() (*CodeBook, *time.Time) {
	clock := time.Unix(0, 0)
	b := NewCodeBook(10*time.Minute, 5, 15*time.Minute)
	b.now = func() time.Time { return clock }
	return b, &clock
}

func wrongFor(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func TestIssueGivesSixDigitsValidTenMinutes(t *testing.T) {
	b, clock := newBook()
	code, expires := b.Issue(testVIN)
	if !regexp.MustCompile(`^\d{6}$`).MatchString(code) {
		t.Fatalf("code = %q, want 6 digits", code)
	}
	if !expires.Equal(clock.Add(10 * time.Minute)) {
		t.Fatalf("expires = %v, want clock+10m", expires)
	}
}

func TestRedeemWorksOnce(t *testing.T) {
	b, _ := newBook()
	code, _ := b.Issue(testVIN)
	if vin, err := b.Redeem("tech-1", code); err != nil || vin != testVIN {
		t.Fatalf("first redeem = %q, %v", vin, err)
	}
	if _, err := b.Redeem("tech-1", code); err != ErrInvalidCode {
		t.Fatalf("second redeem err = %v, want ErrInvalidCode", err)
	}
}

func TestExpiredCodeIsInvalid(t *testing.T) {
	b, clock := newBook()
	code, _ := b.Issue(testVIN)
	*clock = clock.Add(10*time.Minute + time.Second)
	if _, err := b.Redeem("tech-1", code); err != ErrInvalidCode {
		t.Fatalf("err = %v, want ErrInvalidCode", err)
	}
}

func TestReissueReplacesOldCode(t *testing.T) {
	b, _ := newBook()
	c1, _ := b.Issue(testVIN)
	c2, _ := b.Issue(testVIN)
	if c1 != c2 {
		if _, err := b.Redeem("tech-1", c1); err != ErrInvalidCode {
			t.Fatalf("old code err = %v, want ErrInvalidCode", err)
		}
	}
	if vin, err := b.Redeem("tech-1", c2); err != nil || vin != testVIN {
		t.Fatalf("new code = %q, %v", vin, err)
	}
}

func TestRevokedCodeIsInvalid(t *testing.T) {
	b, _ := newBook()
	code, _ := b.Issue(testVIN)
	b.Revoke(testVIN)
	if _, err := b.Redeem("tech-1", code); err != ErrInvalidCode {
		t.Fatalf("err = %v, want ErrInvalidCode", err)
	}
}

func TestFiveWrongTriesLockTechnician(t *testing.T) {
	b, _ := newBook()
	code, _ := b.Issue(testVIN)
	wrong := wrongFor(code)
	for i := 0; i < 5; i++ {
		if _, err := b.Redeem("tech-1", wrong); err != ErrInvalidCode {
			t.Fatalf("try %d err = %v, want ErrInvalidCode", i+1, err)
		}
	}
	if _, err := b.Redeem("tech-1", code); err != ErrLocked {
		t.Fatalf("6th err = %v, want ErrLocked", err)
	}
	if vin, err := b.Redeem("tech-2", code); err != nil || vin != testVIN {
		t.Fatalf("tech-2 = %q, %v", vin, err)
	}
}

func TestSuccessResetsWrongCount(t *testing.T) {
	b, _ := newBook()
	code, _ := b.Issue(testVIN)
	wrong := wrongFor(code)
	for i := 0; i < 4; i++ {
		b.Redeem("tech-1", wrong)
	}
	if _, err := b.Redeem("tech-1", code); err != nil {
		t.Fatal(err)
	}
	code, _ = b.Issue(testVIN)
	wrong = wrongFor(code)
	for i := 0; i < 4; i++ {
		b.Redeem("tech-1", wrong)
	}
	if _, err := b.Redeem("tech-1", code); err != nil {
		t.Fatalf("count was not reset: %v", err)
	}
}

func TestLockoutEndsAfterFifteenMinutes(t *testing.T) {
	b, clock := newBook()
	code, _ := b.Issue(testVIN)
	for i := 0; i < 5; i++ {
		b.Redeem("tech-1", wrongFor(code))
	}
	if _, err := b.Redeem("tech-1", code); err != ErrLocked {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
	*clock = clock.Add(15*time.Minute + time.Second)
	code, _ = b.Issue(testVIN)
	if vin, err := b.Redeem("tech-1", code); err != nil || vin != testVIN {
		t.Fatalf("after lockout = %q, %v", vin, err)
	}
}
