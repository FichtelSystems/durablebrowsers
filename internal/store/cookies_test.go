package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCookieSitesNamesHostsOnly(t *testing.T) {
	file := filepath.Join(t.TempDir(), "Cookies")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(file))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE cookies (host_key TEXT, name TEXT, encrypted_value BLOB)`,
		`INSERT INTO cookies VALUES ('.shop.test', 'a', x'0102'), ('shop.test', 'b', x'03'), ('127.0.0.1', 'user', x'04')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	got, err := CookieSites(file)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"127.0.0.1", "shop.test"}; !slices.Equal(got, want) {
		t.Errorf("sites %v, want %v", got, want)
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the original: %v", err)
	}
	none, err := CookieSites(filepath.Join(t.TempDir(), "missing"))
	if err != nil || len(none) != 0 || none == nil {
		t.Errorf("a missing file: %v %v", none, err)
	}
}
