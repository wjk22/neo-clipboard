//go:build !windows && !(linux && cgo) && !(darwin && cgo)

package main

import (
	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/store"
)

func run(string, *store.Store) error { return platform.ErrUnsupported }
