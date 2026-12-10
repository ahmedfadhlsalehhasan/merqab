package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

type Source struct {
	ID          int64   `json:"id"`
	URL         string  `json:"url"`
	FeedURL     string  `json:"feed_url"`
	FetchMode   string  `json:"fetch_mode"`
	Platform    string  `json:"platform"`
	Name        string  `json:"name"`
	Username    string  `json:"username"`
	Description string  `json:"description"`
	Avatar      string  `json:"avatar"`
	Category    string  `json:"category"`
	IntervalMin int     `json:"interval_min"`
	Status      string  `json:"status"`
	ReceiveAll  int     `json:"receive_all"`
	Notify      int     `json:"notify"`
	Priority    int     `json:"priority"`
	Pinned      int     `json:"pinned"`
	PausedUntil float64 `json:"paused_until"`
	LastCheck   float64 `json:"last_check"`
	LastSuccess float64 `json:"last_success"`
	LastItem    float64 `json:"last_item"`
	LastError   string  `json:"last_error"`
	Created     float64 `json:"created"`
	DeletedAt   float64 `json:"deleted_at"`
	ItemCount   int     `json:"item_count"`
	// كلمات مفتاحية خاصة بالمصدر
	ExcludedProfiles []int64 `json:"excluded_profiles"`
	CustomWords      string  `json:"custom_words"`
	CustomExclude    string  `json:"custom_exclude"`
	CustomMode       string  `json:"custom_mode"`
	// طبقات رصد المواقع
	Methods    []Method `json:"methods"`
	PageHashes []uint32 `json:"page_hashes,omitempty"`
	LoginMiss int `json:"login_miss,omitempty"`
	AvatarTry  float64  `json:"avatar_try,omitempty"`
}

type Profile struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	IncludeWords string  `json:"include_words"`
	ExcludeWords string  `json:"exclude_words"`
	Mode         string  `json:"mode"`
	Color        string  `json:"color"`
	Active       int     `json:"active"`
	Priority     int     `json:"priority"`
	Created      float64 `json:"created"`
}

type Item struct {
	ID         int64   `json:"id"`
	SourceID   int64   `json:"source_id"`
	GUID       string  `json:"guid"`
	Title      string  `json:"title"`
	Summary    string  `json:"summary"`
	Link       string  `json:"link"`
	Image      string  `json:"image"`
	Published  float64 `json:"published"`
	Fetched    float64 `json:"fetched"`
	Matched    string  `json:"matched"`
	ProfileIDs []int64 `json:"profile_ids"`
	Saved      int     `json:"saved"`
	Read       int     `json:"read"`
	Important  int     `json:"important"`
}

type LogEntry struct {
	ID       int64   `json:"id"`
	SourceID int64   `json:"source_id"`
	TS       float64 `json:"ts"`
	Action   string  `json:"action"`
	Detail   string  `json:"detail"`
	Name     string  `json:"name,omitempty"`
}

type metaFile struct {
	Sources  []*Source         `json:"sources"`
	Profiles []*Profile        `json:"profiles"`
	Logs     []*LogEntry       `json:"logs"`
	Settings map[string]string `json:"settings"`
	NextID   int64             `json:"next_id"`
}

type Store struct {
	mu        sync.RWMutex
	dir       string
	Sources   map[int64]*Source
	Profiles  map[int64]*Profile
	Items     []*Item // مرتبة حسب ID تصاعديًا
	itemByID  map[int64]*Item
	guidIndex map[string]bool
	linkIndex map[string]bool
	Logs      []*LogEntry
	Settings  map[string]string
	nextID    int64
	metaDirty bool
	itemDirty bool
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func NewStore(dir string) *Store {
	s := &Store{dir: dir, Sources: map[int64]*Source{}, Profiles: map[int64]*Profile{},
		itemByID: map[int64]*Item{}, guidIndex: map[string]bool{}, linkIndex: map[string]bool{}, Settings: map[string]string{}, nextID: 1}
	os.MkdirAll(filepath.Join(dir, "avatars"), 0o755)
	var m metaFile
	if b, err := os.ReadFile(filepath.Join(dir, "marsad-data.json")); err == nil && json.Unmarshal(b, &m) == nil {
		for _, x := range m.Sources {
			s.Sources[x.ID] = x
		}
		for _, x := range m.Profiles {
			s.Profiles[x.ID] = x
		}
		s.Logs = m.Logs
		if m.Settings != nil {
			s.Settings = m.Settings
		}
		s.nextID = m.NextID
	}
	var items []*Item
	if b, err := os.ReadFile(filepath.Join(dir, "marsad-items.json")); err == nil && json.Unmarshal(b, &items) == nil {
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		s.Items = items
		for _, it := range items {
			s.itemByID[it.ID] = it
			s.guidIndex[guidKey(it.SourceID, it.GUID)] = true
			if it.Link != "" {
				s.linkIndex[guidKey(it.SourceID, normLink(it.Link))] = true
			}
			if it.ID >= s.nextID {
				s.nextID = it.ID + 1
			}
		}
	}
	defaults := map[string]string{"gnews_region": "YE", "retention_days": "60", "default_interval": "5",
		"browser_visible": "0", "browser_path": "", "browser_logged": "0", "sound": "1"}
	for k, v := range defaults {
		if _, ok := s.Settings[k]; !ok {
			s.Settings[k] = v
		}
	}
	for _, src := range s.Sources {
		if src.Status == "updating" {
			src.Status = "active"
		}
	}
	go s.saver()
	return s
}

func guidKey(sid int64, g string) string { return strconv.FormatInt(sid, 10) + "\x00" + g }

func (s *Store) newID() int64 { id := s.nextID; s.nextID++; return id }

func (s *Store) Setting(k string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Settings[k]
}

func (s *Store) SetSetting(k, v string) {
	s.mu.Lock()
	s.Settings[k] = v
	s.metaDirty = true
	s.mu.Unlock()
}

func (s *Store) Log(sid int64, action, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logLocked(sid, action, detail)
}

func (s *Store) logLocked(sid int64, action, detail string) {
	s.Logs = append(s.Logs, &LogEntry{ID: s.newID(), SourceID: sid, TS: now(), Action: action, Detail: cut(detail, 300)})
	if len(s.Logs) > 3000 {
		s.Logs = s.Logs[len(s.Logs)-2500:]
	}
	s.metaDirty = true
}

// UpdateSource ينفّذ تعديلًا على مصدر تحت القفل.
func (s *Store) UpdateSource(id int64, fn func(*Source)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.Sources[id]
	if src == nil {
		return false
	}
	fn(src)
	s.metaDirty = true
	return true
}

func (s *Store) GetSource(id int64) *Source {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if src := s.Sources[id]; src != nil {
		c := *src
		return &c
	}
	return nil
}

func (s *Store) ActiveProfiles() []*Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*Profile
	for _, p := range s.Profiles {
		if p.Active == 1 {
			c := *p
			out = append(out, &c)
		}
	}
	return out
}

func (s *Store) MarkDirty() {
	s.mu.Lock()
	s.metaDirty, s.itemDirty = true, true
	s.mu.Unlock()
}

func writeAtomic(path string, v interface{}) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) Save() {
	s.mu.Lock()
	var meta *metaFile
	if s.metaDirty {
		meta = &metaFile{Settings: map[string]string{}, NextID: s.nextID, Logs: s.Logs}
		for _, x := range s.Sources {
			meta.Sources = append(meta.Sources, x)
		}
		for _, x := range s.Profiles {
			meta.Profiles = append(meta.Profiles, x)
		}
		for k, v := range s.Settings {
			meta.Settings[k] = v
		}
		b, _ := json.Marshal(meta) // نسخة لحظية تحت القفل
		s.metaDirty = false
		s.mu.Unlock()
		tmp := filepath.Join(s.dir, "marsad-data.json")
		os.WriteFile(tmp+".tmp", b, 0o644)
		os.Rename(tmp+".tmp", tmp)
		s.mu.Lock()
	}
	if s.itemDirty {
		b, _ := json.Marshal(s.Items)
		s.itemDirty = false
		s.mu.Unlock()
		p := filepath.Join(s.dir, "marsad-items.json")
		os.WriteFile(p+".tmp", b, 0o644)
		os.Rename(p+".tmp", p)
		return
	}
	s.mu.Unlock()
}

func (s *Store) saver() {
	for {
		time.Sleep(4 * time.Second)
		s.Save()
	}
}
