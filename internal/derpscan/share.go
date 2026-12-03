package derpscan

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"tailscale.com/tailcfg"
)

const (
	shareVersion = 1
	shareKind    = "tailcat-box-relays"
	// MaxShareBytes caps a shared relay list. API keys are never included.
	MaxShareBytes = 512 << 10
)

// shareCandidate is one relay in a shared file. Latency is left out:
// it was measured on the sender's network and is meaningless elsewhere.
type shareCandidate struct {
	RegionID int    `json:"regionId"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
}

// Share is a scanned relay list another Tailcat Box can import
// without spending search-engine quota.
type Share struct {
	V          int              `json:"v"`
	Kind       string           `json:"kind"`
	ScannedAt  time.Time        `json:"scannedAt"`
	Candidates []shareCandidate `json:"candidates"`
	Map        *tailcfg.DERPMap `json:"map"`
}

// ExportShare serialises the healthy scanned relays. It omits search keys
// and the local speed-test results.
func (m *Manager) ExportShare() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.c.Candidates) == 0 || m.c.Map == nil {
		return nil, fmt.Errorf("no relays to share")
	}
	ok := map[int]bool{}
	cands := make([]shareCandidate, 0, len(m.c.Candidates))
	for _, c := range m.c.Candidates {
		ok[c.RegionID] = true
		cands = append(cands, shareCandidate{
			RegionID: c.RegionID,
			Name:     c.Name,
			Host:     c.Host,
			Port:     c.Port,
		})
	}
	doc := Share{
		V:          shareVersion,
		Kind:       shareKind,
		ScannedAt:  m.c.ScannedAt,
		Candidates: cands,
		Map:        KeepRegions(m.c.Map, ok),
	}
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(body) > MaxShareBytes {
		return nil, fmt.Errorf("relay share is too large")
	}
	return body, nil
}

// ImportShare replaces the local scanned list with one from another device.
// Speed-test numbers in the file are ignored; the receiver measures again.
func (m *Manager) ImportShare(raw []byte) error {
	if len(raw) == 0 || len(raw) > MaxShareBytes {
		return fmt.Errorf("not a relay share")
	}
	var doc Share
	if err := json.Unmarshal(raw, &doc); err != nil || doc.V != shareVersion || doc.Kind != shareKind {
		return fmt.Errorf("not a relay share")
	}
	ok := map[int]bool{}
	var cands []Candidate
	seen := map[int]bool{}
	for _, c := range doc.Candidates {
		if seen[c.RegionID] || c.RegionID < FirstRegionID || c.RegionID > LastRegionID {
			continue
		}
		if doc.Map == nil || doc.Map.Regions[tailcfg.DERPRegionID(c.RegionID)] == nil {
			continue
		}
		host := strings.TrimSpace(c.Host)
		if host == "" || c.Port <= 0 || c.Port > 65535 {
			continue
		}
		seen[c.RegionID] = true
		ok[c.RegionID] = true
		cands = append(cands, Candidate{
			RegionID: c.RegionID,
			Name:     strings.TrimSpace(c.Name),
			Host:     host,
			Port:     c.Port,
		})
	}
	if len(cands) == 0 {
		return fmt.Errorf("relay share is empty")
	}
	scanned := doc.ScannedAt
	if scanned.IsZero() {
		scanned = m.now()
	}
	m.mu.Lock()
	m.c.Candidates = cands
	m.c.Map = KeepRegions(doc.Map, ok)
	m.c.ScannedAt = scanned
	m.lastErr = ""
	m.mu.Unlock()
	m.save()
	m.changed()
	return nil
}
