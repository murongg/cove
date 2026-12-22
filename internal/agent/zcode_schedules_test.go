package agent

import (
	"os"
	"path/filepath"
	"testing"

	sqlite3 "github.com/ncruces/go-sqlite3"
)

func TestZCodeSessionSchedules(t *testing.T) {
	t.Setenv("ZCODE_HOME", t.TempDir())
	t.Setenv("ZCODE_DATA_BASE_DIR", "")
	path := zcodeSessionDB()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite3.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Exec(`CREATE TABLE message(id TEXT,session_id TEXT,sequence INTEGER,data TEXT);
	CREATE TABLE part(message_id TEXT,session_id TEXT,sequence INTEGER,data TEXT);
	INSERT INTO message VALUES ('m','chat',1,'{"role":"assistant"}');
	INSERT INTO part VALUES
	('m','chat',1,'{"type":"tool","tool":"CronCreate","state":{"status":"completed","output":"{\"automation\":{\"automationId\":\"a\",\"title\":\"Review\",\"enabled\":true,\"lifecycleStatus\":\"active\",\"nextRunAt\":2200000000000}}"}}'),
	('m','chat',2,'{"type":"tool","tool":"CronList","state":{"status":"completed","output":{"automations":[{"automationId":"a","enabled":true,"lifecycleStatus":"active","title":"Recheck","nextRunAt":2300000000000},{"automationId":"b","enabled":true,"lifecycleStatus":"active","title":"Unrelated","nextRunAt":2200000000000}]}}}'),
	('m','chat',3,'{"type":"tool","tool":"CronDelete","state":{"status":"failed","output":{"deleted":true,"id":"a"}}}');`); err != nil {
		t.Fatal(err)
	}
	got, err := ListSchedules(t.Context(), ProviderZCode, "chat")
	if err != nil || len(got) != 1 || got[0].Name != "Recheck" || got[0].Next.UnixMilli() != 2300000000000 {
		t.Fatalf("ZCode timers: %+v, %v", got, err)
	}
	if err := db.Exec(`INSERT INTO part VALUES ('m','chat',4,'{"type":"tool","tool":"CronDelete","state":{"status":"completed","output":{"deleted":true,"id":"a"}}}')`); err != nil {
		t.Fatal(err)
	}
	if got, err := ListSchedules(t.Context(), ProviderZCode, "chat"); err != nil || len(got) != 0 {
		t.Fatalf("after cancellation: %+v, %v", got, err)
	}
}
