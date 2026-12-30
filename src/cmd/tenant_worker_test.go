package cmd

import (
	"database/sql"
	"os"
	"os/exec"
	"testing"

	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/pgtest"
	"github.com/aldinokemal/go-whatsapp-web-multidevice/pkg/sqlite"
)

func TestGuestScheduledWorkGeneration(t *testing.T) {
	db, err := sql.Open(sqlite.DriverName, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE TABLE scheduled_sends(status TEXT,lease_token TEXT,lease_until INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err = prepareGeneration(db, "initial"); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"active", "running", "paused", "failed", "completed"} {
		if _, err = db.Exec("INSERT INTO scheduled_sends VALUES (?,'lease',42)", status); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		subject string
		want    int
	}{{"initial", 0}, {"rotated", 4}} {
		if err = prepareGeneration(db, tc.subject); err != nil {
			t.Fatal(err)
		}
		var got int
		if err = db.QueryRow("SELECT COUNT(*) FROM scheduled_sends WHERE status='cancelled' AND lease_token='' AND lease_until IS NULL").Scan(&got); err != nil || got != tc.want {
			t.Fatalf("cancelled %d, want %d, err %v", got, tc.want, err)
		}
	}
}

// Exercise the complete HTTP upgrade and rollback with an ephemeral schema.
// Supply absolute binary paths because the rehearsal changes directories.
func TestGuestPostgresRehearsal(t *testing.T) {
	if os.Getenv("GOWA_TEST_BINARY") == "" {
		t.Skip("set GOWA_TEST_BINARY for the isolated binary rehearsal")
	}
	_, uri := pgtest.Open(t)
	cmd := exec.CommandContext(t.Context(), "python3", "../../tools/test_multitenancy.py")
	cmd.Env = append(os.Environ(), "GOWA_TEST_EMPTY_REGISTRY_URI="+uri)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("guest rehearsal failed: %v\n%s", err, output)
	}
}
