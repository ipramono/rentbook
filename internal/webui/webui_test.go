package webui

import (
	"io/fs"
	"testing"
)

func TestServesSomething(t *testing.T) {
	if _, err := fs.Stat(FS(), "index.html"); err != nil {
		t.Fatalf("no index.html (built=%v): %v", Built(), err)
	}
}
