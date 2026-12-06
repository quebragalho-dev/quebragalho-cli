package tools

import (
	"math/big"
	"strings"
	"sync"
)

type mediaQuotes struct {
	mu    sync.Mutex
	byKey map[string]string
}

func (q *mediaQuotes) store(key, priceBRL string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.byKey == nil {
		q.byKey = map[string]string{}
	}
	q.byKey[key] = priceBRL
}

func (q *mediaQuotes) consume(key string) (priceBRL string, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	priceBRL, ok = q.byKey[key]
	if ok {
		delete(q.byKey, key)
	}
	return priceBRL, ok
}

func mediaQuoteKey(parts ...string) string {
	return strings.Join(parts, "\x00")
}

func quotePriceHigher(recalculated, approved string) bool {
	r, ok := new(big.Rat).SetString(strings.TrimSpace(recalculated))
	if !ok {
		return true
	}
	a, ok := new(big.Rat).SetString(strings.TrimSpace(approved))
	if !ok {
		return true
	}
	return r.Cmp(a) > 0
}
