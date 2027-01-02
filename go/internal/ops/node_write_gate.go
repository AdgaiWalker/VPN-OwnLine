package ops

import (
	"context"
	"errors"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

// ErrNodeWriteBusy indicates another node mutation held the write gate until timeout.
var ErrNodeWriteBusy = errors.New("another node operation is in progress")

// NodeWriteGate serializes mutating node operations with a bounded wait timeout
// before acquiring the filesystem exclusive lock on nodes.json.
type NodeWriteGate struct {
	sem     chan struct{}
	timeout time.Duration
}

func NewNodeWriteGate() *NodeWriteGate {
	return &NodeWriteGate{
		sem:     make(chan struct{}, 1),
		timeout: 15 * time.Second,
	}
}

func (g *NodeWriteGate) WithExclusive(ctx context.Context, nodes *core.NodeManager, fn func(*core.NodeManager) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timeout := 15 * time.Second
	if g != nil && g.timeout > 0 {
		timeout = g.timeout
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if g != nil && g.sem != nil {
		select {
		case g.sem <- struct{}{}:
			defer func() { <-g.sem }()
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ErrNodeWriteBusy
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nodes.WithExclusiveCtx(waitCtx, func(tx *core.NodeManager) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fn(tx)
	})
}
