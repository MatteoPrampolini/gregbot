package main

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"log"
	"os"
	"sync"
	"time"
)

const stateFilePath = "bot_state.json"

type PersistedState struct {
	LastStartedAt *time.Time `json:"lastStartedAt,omitempty"`
	LastStoppedAt *time.Time `json:"lastStoppedAt,omitempty"`
}

type RuntimeState struct {
	mu            sync.RWMutex
	LastStartedAt *time.Time
	LastStoppedAt *time.Time
}

var runtimeState RuntimeState

func initRuntimeState() {
	stored := loadPersistedState()

	runtimeState.mu.Lock()
	runtimeState.LastStartedAt = cloneTime(stored.LastStartedAt)
	runtimeState.LastStoppedAt = cloneTime(stored.LastStoppedAt)
	runtimeState.mu.Unlock()
}

func loadPersistedState() PersistedState {
	data, err := ioutil.ReadFile(stateFilePath)
	if err != nil {
		if os.IsNotExist(err) {
			fallback := PersistedState{}
			if saveErr := savePersistedState(fallback); saveErr != nil {
				log.Printf("[state] failed to create %s: %v", stateFilePath, saveErr)
			}
			return fallback
		}

		log.Printf("[state] failed to read %s: %v", stateFilePath, err)
		return PersistedState{}
	}

	var stored PersistedState
	if err := json.Unmarshal(data, &stored); err != nil {
		log.Printf("[state] invalid JSON in %s: %v", stateFilePath, err)
		return PersistedState{}
	}

	return stored
}

func savePersistedState(stored PersistedState) error {
	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}

	tmpPath := stateFilePath + ".tmp"
	if err := ioutil.WriteFile(tmpPath, data, 0644); err != nil {
		return err
	}

	return os.Rename(tmpPath, stateFilePath)
}

func saveCurrentRuntimeState() error {
	runtimeState.mu.RLock()
	snapshot := PersistedState{
		LastStartedAt: cloneTime(runtimeState.LastStartedAt),
		LastStoppedAt: cloneTime(runtimeState.LastStoppedAt),
	}
	runtimeState.mu.RUnlock()

	return savePersistedState(snapshot)
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}

	copy := *value
	return &copy
}

func getLastStartedAt() (time.Time, bool) {
	runtimeState.mu.RLock()
	defer runtimeState.mu.RUnlock()

	if runtimeState.LastStartedAt == nil {
		return time.Time{}, false
	}

	return *runtimeState.LastStartedAt, true
}

func getLastStoppedAt() (time.Time, bool) {
	runtimeState.mu.RLock()
	defer runtimeState.mu.RUnlock()

	if runtimeState.LastStoppedAt == nil {
		return time.Time{}, false
	}

	return *runtimeState.LastStoppedAt, true
}

func recordStartNow() error {
	now := time.Now()

	runtimeState.mu.Lock()
	runtimeState.LastStartedAt = cloneTime(&now)
	runtimeState.mu.Unlock()

	return saveCurrentRuntimeState()
}

func recordStopNow() error {
	now := time.Now()

	runtimeState.mu.Lock()
	runtimeState.LastStoppedAt = cloneTime(&now)
	runtimeState.mu.Unlock()

	return saveCurrentRuntimeState()
}

func formatLastPowerEventForUser() string {
	lastStartedAt, hasStart := getLastStartedAt()
	lastStoppedAt, hasStop := getLastStoppedAt()

	switch {
	case !hasStart && !hasStop:
		return "never"
	case hasStart && (!hasStop || lastStartedAt.After(lastStoppedAt)):
		return "started " + formatElapsedTimeForUser(lastStartedAt)
	default:
		return "stopped " + formatElapsedTimeForUser(lastStoppedAt)
	}
}

func formatElapsedTimeForUser(timestamp time.Time) string {
	now := time.Now()
	if timestamp.After(now) {
		return "on " + timestamp.Format("02/01/2006 at 15:04")
	}

	if sameDay(now, timestamp) {
		diff := now.Sub(timestamp)

		switch {
		case diff < time.Minute:
			return "just now"
		case diff < time.Hour:
			minutes := int(diff / time.Minute)
			if minutes == 1 {
				return "1 minute ago"
			}
			return fmt.Sprintf("%d minutes ago", minutes)
		default:
			hours := int(diff / time.Hour)
			if hours == 1 {
				return "1 hour ago"
			}
			return fmt.Sprintf("%d hours ago", hours)
		}
	}

	if isYesterday(now, timestamp) {
		return "yesterday"
	}

	days := daysBetween(timestamp, now)
	if days < 7 {
		return fmt.Sprintf("%d days ago", days)
	}

	return "on " + timestamp.Format("02/01/2006 at 15:04")
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func isYesterday(now, timestamp time.Time) bool {
	return daysBetween(timestamp, now) == 1
}

func daysBetween(older, newer time.Time) int {
	olderStart := time.Date(older.Year(), older.Month(), older.Day(), 0, 0, 0, 0, older.Location())
	newerStart := time.Date(newer.Year(), newer.Month(), newer.Day(), 0, 0, 0, 0, newer.Location())
	return int(newerStart.Sub(olderStart).Hours() / 24)
}
