// Package storeversion protects the session store from incompatible host binaries.
package storeversion

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const Supported = 1

// Read never creates a database. Version zero is the original store.
func Read(path string) (int, error) {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var v int
	err = db.QueryRow("PRAGMA user_version").Scan(&v)
	return v, err
}

func Check(version, supported int) error {
	if version > supported {
		return fmt.Errorf("session store version %d needs a newer host (this host supports %d); install a compatible release, keeping the existing store", version, supported)
	}
	return nil
}

// Probe asks a binary without opening the store. Older binaries fail closed.
func Probe(ctx context.Context, binary string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "store-version").Output()
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}
