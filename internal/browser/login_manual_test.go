package browser

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestLoginVisible(t *testing.T) {
	if os.Getenv("LIBRUS_MANUAL_LOGIN") == "" {
		t.Skip("set LIBRUS_MANUAL_LOGIN=1 to open a visible browser")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	state, err := Login(ctx)
	if err == nil {
		t.Fatalf("unexpected successful login without credentials: %+v", state)
	}
	t.Logf("Login ended as expected: %v", err)
}
