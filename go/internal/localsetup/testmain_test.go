package localsetup

import (
	"os"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestMain(m *testing.M) {
	store.SetSkipFsyncForTest(true)
	os.Exit(m.Run())
}
