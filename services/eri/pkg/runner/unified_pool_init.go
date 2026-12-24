package runner

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/samber/oops"
)

func (p *UnifiedProcessPool) prewarmedTargetsSnapshot() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return slices.Clone(p.cfg.PrewarmedTargets)
}

func (p *UnifiedProcessPool) isPrewarmedTarget(target string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return slices.Contains(p.cfg.PrewarmedTargets, target)
}

// Initialize pre-warms configured target daemons sequentially in the caller's context.
func (p *UnifiedProcessPool) Initialize(ctx context.Context) error {
	if p.isClosed() {
		return oops.In(errDomain).Errorf("process pool is closed")
	}
	for _, target := range p.prewarmedTargetsSnapshot() {
		if p.isClosed() {
			return oops.In(errDomain).Errorf("process pool is closed")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !p.isPrewarmedTarget(target) {
			continue
		}
		initCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		if err := p.prewarmTarget(initCtx, target); err != nil {
			log.Printf("[UnifiedProcessPool] Warning: pre-warming target %q failed: %v", target, err)
		} else {
			log.Printf("[UnifiedProcessPool] Pre-warmed target %q successfully", target)
		}
		cancel()
	}
	return nil
}
