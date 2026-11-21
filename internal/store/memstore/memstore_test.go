package memstore

import (
	"testing"

	"github.com/ipramono/rentbook/internal/store"
	"github.com/ipramono/rentbook/internal/store/storetest"
)

func TestContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Store { return New() })
}
