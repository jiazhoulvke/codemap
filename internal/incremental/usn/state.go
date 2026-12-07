package usn

import (
	"database/sql"
	"fmt"
	"strconv"
)

// journalState is the result of FSCTL_QUERY_USN_JOURNAL.
type journalState struct {
	JournalID string
	FirstUSN  uint64
	NextUSN   uint64
}

// state persists the USN cursor in the metadata KV table (no schema change).
type state struct {
	db *sql.DB
}

func newState(db *sql.DB) *state { return &state{db: db} }

func (s *state) get(key string) string {
	var v string
	if err := s.db.QueryRow(`SELECT value FROM metadata WHERE key=?`, key).Scan(&v); err != nil {
		return ""
	}
	return v
}

func (s *state) set(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		key, value)
	return err
}

func (s *state) load() (journalID, volume, serial string, nextUSN uint64) {
	journalID = s.get("usn_journal_id")
	volume = s.get("usn_volume")
	serial = s.get("usn_volume_serial")
	next, _ := strconv.ParseUint(s.get("usn_next_usn"), 10, 64)
	return journalID, volume, serial, next
}

func (s *state) save(journalID, volume, serial string, nextUSN uint64) error {
	if err := s.set("usn_journal_id", journalID); err != nil {
		return err
	}
	if err := s.set("usn_volume", volume); err != nil {
		return err
	}
	if err := s.set("usn_volume_serial", serial); err != nil {
		return err
	}
	if err := s.set("usn_next_usn", strconv.FormatUint(nextUSN, 10)); err != nil {
		return err
	}
	return nil
}

func (s *state) mismatched(journalID, volume string) bool {
	savedJournal, savedVolume, _, _ := s.load()
	return savedJournal != "" && (savedJournal != journalID || savedVolume != volume)
}

var _ = fmt.Sprintf
