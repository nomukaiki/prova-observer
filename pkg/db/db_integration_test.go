package db

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestPostgresTurnsJITOff(t *testing.T) {
	url := os.Getenv("PROVA_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("PROVA_TEST_POSTGRES_URL not set")
	}
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	for _, tc := range []struct{ name, url, want string }{
		{"by default", url, "off"},
		{"unless the URL sets it", url + sep + "jit=on", "on"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PROVA_POSTGRES_URL", tc.url)
			pg, err := Postgres(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer pg.Close()
			var got string
			if err := pg.QueryRow(context.Background(), "SHOW jit").Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("jit = %s, want %s", got, tc.want)
			}
		})
	}
}
