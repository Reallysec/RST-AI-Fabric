// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	keyCacheTTL     = 30 * time.Second
	catalogCacheTTL = time.Minute
	// maxCachedKeys bounds the cache for keys that do not exist: anyone can ask
	// for any number of them.
	maxCachedKeys = 10000
)

// Catalog caches API keys (by hash), models (by public name and alias) and
// project budgets. The control plane calls Invalidate after any write.
type Catalog struct {
	store *store.Store

	mu        sync.RWMutex
	keys      map[string]cachedKey
	models    map[string]*store.Model // enabled models by name and alias
	modelList []*store.Model          // all enabled models, each once
	budgets   map[string]store.ProjectBudget
	loadedAt  time.Time
	gen       uint64 // counts Invalidate calls; a read that spans one is not cached
}

// staleReads is how often a read that an Invalidate overtook is repeated. After
// that its result is used once and not cached.
const staleReads = 3

type cachedKey struct {
	key *store.APIKey // nil = known-missing
	at  time.Time
}

func NewCatalog(s *store.Store) *Catalog {
	return &Catalog{store: s, keys: map[string]cachedKey{}}
}

func (c *Catalog) Invalidate() {
	c.mu.Lock()
	c.keys = map[string]cachedKey{}
	c.models = nil
	c.gen++
	c.mu.Unlock()
}

// sweep drops expired keys.
func (c *Catalog) sweep(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.keys, func(_ string, ck cachedKey) bool { return now.Sub(ck.at) >= keyCacheTTL })
}

func (c *Catalog) KeyByHash(ctx context.Context, hash string) (*store.APIKey, error) {
	for try := 1; ; try++ {
		now := time.Now()
		c.mu.RLock()
		ck, ok := c.keys[hash]
		gen := c.gen
		c.mu.RUnlock()
		if ok && now.Sub(ck.at) < keyCacheTTL {
			return ck.key, nil
		}
		k, err := c.store.KeyByHash(ctx, hash)
		if err == store.ErrNotFound {
			k, err = nil, nil
		}
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		current := c.gen == gen
		if current && (k != nil || len(c.keys) < maxCachedKeys) {
			c.keys[hash] = cachedKey{key: k, at: now}
		}
		c.mu.Unlock()
		if current || try == staleReads {
			return k, nil
		}
	}
}

// catalogView is one consistent read of the models and budgets.
type catalogView struct {
	models  map[string]*store.Model
	list    []*store.Model
	budgets map[string]store.ProjectBudget
}

func (c *Catalog) load(ctx context.Context) (catalogView, error) {
	for try := 1; ; try++ {
		c.mu.RLock()
		v := catalogView{c.models, c.modelList, c.budgets}
		fresh := c.models != nil && time.Since(c.loadedAt) < catalogCacheTTL
		gen := c.gen
		c.mu.RUnlock()
		if fresh {
			return v, nil
		}
		v, err := c.read(ctx)
		if err != nil {
			return v, err
		}
		c.mu.Lock()
		current := c.gen == gen
		if current {
			c.models, c.modelList, c.budgets, c.loadedAt = v.models, v.list, v.budgets, time.Now()
		}
		c.mu.Unlock()
		if current || try == staleReads {
			return v, nil
		}
	}
}

func (c *Catalog) read(ctx context.Context) (catalogView, error) {
	list, err := c.store.ListModels(ctx)
	if err != nil {
		return catalogView{}, err
	}
	budgets, err := c.store.ProjectBudgets(ctx)
	if err != nil {
		return catalogView{}, err
	}
	byName := map[string]*store.Model{}
	var enabled []*store.Model
	for _, m := range list {
		if !m.Enabled {
			continue
		}
		enabled = append(enabled, m)
		byName[m.Name] = m
	}
	for _, m := range enabled { // aliases never shadow a real model name
		for _, a := range m.Aliases {
			if _, taken := byName[a]; !taken {
				byName[a] = m
			}
		}
	}
	return catalogView{byName, enabled, budgets}, nil
}

// Model resolves a public name or alias to an enabled model (nil if none).
func (c *Catalog) Model(ctx context.Context, name string) (*store.Model, error) {
	v, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	return v.models[name], nil
}

// Models returns every enabled model once.
func (c *Catalog) Models(ctx context.Context) ([]*store.Model, error) {
	v, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	return v.list, nil
}

func (c *Catalog) ProjectBudget(ctx context.Context, projectID string) (store.ProjectBudget, error) {
	v, err := c.load(ctx)
	if err != nil {
		return store.ProjectBudget{}, err
	}
	return v.budgets[projectID], nil
}
