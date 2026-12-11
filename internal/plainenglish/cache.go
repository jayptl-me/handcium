package plainenglish

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// SiteKey is scheme+host+path, query/fragment/trailing slash stripped,
// lowercased. A bare host ("x.com") keys as itself.
func SiteKey(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Hostname() == "" {
		return strings.TrimRight(strings.ToLower(trimmed), "/")
	}
	netloc := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" {
		netloc += ":" + port
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "" {
		scheme = "https"
	}
	return scheme + "://" + netloc + strings.TrimRight(u.Path, "/")
}

// IntentKey makes the same instruction typed twice land on the same key.
func IntentKey(intent string) string {
	return strings.Join(wordRe.FindAllString(strings.ToLower(intent), -1), " ")
}

// CacheEntry is one learned row; the JSON fields are the Python file's.
type CacheEntry struct {
	Site   string `json:"site"`
	Intent string `json:"intent"`
	Ref    string `json:"ref"`
	Role   string `json:"role"`
	Name   string `json:"name"`
}

type cacheFile struct {
	Version int            `json:"version"`
	Entries []cacheEntryIO `json:"entries"`
}

type cacheEntryIO struct {
	Site   string  `json:"site"`
	Intent string  `json:"intent"`
	Ref    string  `json:"ref"`
	Role   *string `json:"role"`
	Name   *string `json:"name"`
}

// DefaultCachePath resolves .plainenglish-cache.json beside the executable,
// honoring PLAINENGLISH_CACHE_PATH. Tests always pass explicit paths.
func DefaultCachePath() string {
	if v := os.Getenv("PLAINENGLISH_CACHE_PATH"); v != "" {
		return v
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), ".plainenglish-cache.json")
	}
	return ".plainenglish-cache.json"
}

// CachePath is the default cache file, mirroring Python's CACHE_PATH.
var CachePath = DefaultCachePath()

// Cache is the learned intent->ref store. The file is read once; Recall
// never touches disk. Writes stay atomic (temp file, then rename).
type Cache struct {
	Path string

	once    sync.Once
	mu      sync.Mutex
	byKey   sync.Map // "site\x00intent" -> CacheEntry
	keys    []string // oldest first, for cap and write order
	entries []CacheEntry
	loaded  bool
}

// NewCache binds a cache to path ("" means the default path).
func NewCache(path string) *Cache {
	if path == "" {
		path = CachePath
	}
	return &Cache{Path: path}
}

func cacheKey(site, intent string) string { return site + "\x00" + intent }

func (c *Cache) load() {
	c.once.Do(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.loadLocked()
	})
}

func (c *Cache) loadLocked() {
	c.loaded = true
	c.entries = nil
	c.keys = nil
	data, err := os.ReadFile(c.Path)
	if err != nil {
		return
	}
	var f struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return
	}
	for _, raw := range f.Entries {
		var e cacheEntryIO
		if err := json.Unmarshal(raw, &e); err != nil {
			continue
		}
		entry := CacheEntry{Site: e.Site, Intent: e.Intent, Ref: e.Ref}
		if e.Role != nil {
			entry.Role = *e.Role
		}
		if e.Name != nil {
			entry.Name = *e.Name
		}
		k := cacheKey(entry.Site, entry.Intent)
		if _, dup := c.byKey.Load(k); dup {
			c.removeKeyLocked(k)
		}
		c.byKey.Store(k, entry)
		c.keys = append(c.keys, k)
		c.entries = append(c.entries, entry)
	}
}

func (c *Cache) removeKeyLocked(key string) {
	for i, k := range c.keys {
		if k == key {
			c.keys = append(c.keys[:i], c.keys[i+1:]...)
			break
		}
	}
	for i, e := range c.entries {
		if cacheKey(e.Site, e.Intent) == key {
			c.entries = append(c.entries[:i], c.entries[i+1:]...)
			break
		}
	}
	c.byKey.Delete(key)
}

func (c *Cache) writeLocked() error {
	f := cacheFile{Version: CacheVersion, Entries: make([]cacheEntryIO, 0, len(c.entries))}
	for _, e := range c.entries {
		role, name := e.Role, e.Name
		f.Entries = append(f.Entries, cacheEntryIO{
			Site: e.Site, Intent: e.Intent, Ref: e.Ref, Role: &role, Name: &name,
		})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(f); err != nil {
		return err
	}
	if dir := filepath.Dir(c.Path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp := fmt.Sprintf("%s.tmp-%d", c.Path, os.Getpid())
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.Path)
}

// Remember records that intent on site meant ref. Newest entry wins.
func (c *Cache) Remember(site, intent, ref, role, name string) error {
	if site == "" || intent == "" || ref == "" {
		return PlainEnglishError("remember needs site, intent and ref")
	}
	c.load()
	key := cacheKey(SiteKey(site), IntentKey(intent))
	entry := CacheEntry{Site: SiteKey(site), Intent: IntentKey(intent), Ref: ref, Role: role, Name: name}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, dup := c.byKey.Load(key); dup {
		c.removeKeyLocked(key)
	}
	c.byKey.Store(key, entry)
	c.keys = append(c.keys, key)
	c.entries = append(c.entries, entry)
	for len(c.entries) > CacheCap {
		c.removeKeyLocked(c.keys[0])
	}
	return c.writeLocked()
}

// Recall returns the remembered role+name for site+intent, or nil.
func (c *Cache) Recall(site, intent string) *CacheEntry {
	if site == "" || intent == "" {
		return nil
	}
	c.load()
	v, ok := c.byKey.Load(cacheKey(SiteKey(site), IntentKey(intent)))
	if !ok {
		return nil
	}
	entry := v.(CacheEntry)
	return &entry
}

// Forget removes the whole cache file and clears memory.
func (c *Cache) Forget() (bool, error) {
	c.load()
	c.mu.Lock()
	c.byKey.Range(func(k, _ any) bool { c.byKey.Delete(k); return true })
	c.keys = nil
	c.entries = nil
	c.mu.Unlock()
	err := os.Remove(c.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Len reports how many entries the cache holds (loading once).
func (c *Cache) Len() int {
	c.load()
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

var defaultCache = NewCache("")

// DefaultCache returns the process-wide cache at CachePath.
func DefaultCache() *Cache { return defaultCache }

// Remember records on the default cache (mirrors Python's remember).
func Remember(site, intent, ref, role, name string) error {
	return defaultCache.Remember(site, intent, ref, role, name)
}

// Recall reads the default cache (mirrors Python's recall).
func Recall(site, intent string) *CacheEntry { return defaultCache.Recall(site, intent) }

// ForgetCache removes the default cache file (mirrors Python's forget_cache).
func ForgetCache() (bool, error) { return defaultCache.Forget() }
