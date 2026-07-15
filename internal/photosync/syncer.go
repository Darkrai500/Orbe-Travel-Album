// Package photosync polls each connected user's Google Drive folder and ingests
// new photos into the database, notifying an optional events channel on each
// successful ingest. Drive connections are per-user (db.drive_accounts): the
// Manager runs one independent sync loop per enabled account, each ingesting
// photos attributed to that user (photos.added_by).
package photosync

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"orbe/internal/db"
	"orbe/internal/drive"
	"orbe/internal/ingest"
	"orbe/internal/storage"
)

// Manager runs a Drive sync loop for every enabled drive_account.
type Manager struct {
	db       *sql.DB
	store    storage.Store
	interval time.Duration
	// events receives a Photo for each newly ingested photo, or nil if the
	// channel is not needed. The channel must be drained by the caller.
	events chan<- *db.Photo
	// geocoder resolves fine-grained place names, or nil to keep the offline
	// country-level place.
	geocoder ingest.PlaceGeocoder

	ctx     context.Context
	mu      sync.Mutex
	running map[int64]bool // userID -> a sync loop is active
}

// NewManager creates a sync Manager. Pass nil for events to skip notifications,
// and nil for geocoder to skip online place resolution.
func NewManager(database *sql.DB, store storage.Store, interval time.Duration, events chan<- *db.Photo, geocoder ingest.PlaceGeocoder) *Manager {
	return &Manager{
		db:       database,
		store:    store,
		interval: interval,
		events:   events,
		geocoder: geocoder,
		ctx:      context.Background(),
		running:  make(map[int64]bool),
	}
}

// Start begins reconciling enabled Drive accounts: it launches a sync loop per
// account immediately and re-checks for newly connected accounts every
// interval. It stops when ctx is cancelled.
func (m *Manager) Start(ctx context.Context) {
	m.ctx = ctx
	go func() {
		m.reconcile()
		t := time.NewTicker(m.interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				m.reconcile()
			case <-ctx.Done():
				return
			}
		}
	}()
}

// TriggerUser ensures a sync loop is running for userID and kicks an immediate
// pass. Call it right after a user connects (or reconnects) their Drive.
func (m *Manager) TriggerUser(userID int64) {
	m.ensureLoop(userID)
}

func (m *Manager) reconcile() {
	accounts, err := db.ListEnabledDriveAccounts(m.db)
	if err != nil {
		log.Printf("photosync: list drive accounts: %v", err)
		return
	}
	for _, a := range accounts {
		m.ensureLoop(a.UserID)
	}
}

func (m *Manager) ensureLoop(userID int64) {
	m.mu.Lock()
	if m.running[userID] {
		m.mu.Unlock()
		return
	}
	m.running[userID] = true
	m.mu.Unlock()
	go m.loop(userID)
}

func (m *Manager) loop(userID int64) {
	defer func() {
		m.mu.Lock()
		delete(m.running, userID)
		m.mu.Unlock()
	}()

	if !m.syncUser(userID) {
		return
	}
	t := time.NewTicker(m.interval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			if !m.syncUser(userID) {
				return
			}
		case <-m.ctx.Done():
			return
		}
	}
}

// syncUser performs one sync pass. It returns false when the account is no
// longer syncable (disabled or disconnected), so the caller's loop should stop.
func (m *Manager) syncUser(userID int64) bool {
	if m.ctx.Err() != nil {
		return false
	}
	account, err := db.GetDriveAccount(m.db, userID)
	if err != nil {
		log.Printf("photosync[user %d]: read account: %v", userID, err)
		return true // transient — keep the loop alive
	}
	if account == nil || !account.Connected() {
		return false // user disconnected; stop the loop
	}

	client, err := m.buildClient(account)
	if err != nil {
		log.Printf("photosync[user %d]: build client: %v", userID, err)
		_ = db.SetDriveSyncStatus(m.db, userID, err.Error())
		return true
	}

	files, nextToken, err := client.ListNewFiles(m.ctx, account.PageToken)
	if err != nil {
		log.Printf("photosync[user %d]: list files: %v", userID, err)
		_ = db.SetDriveSyncStatus(m.db, userID, err.Error())
		return true
	}

	ingested := 0
	uid := userID
	for _, f := range files {
		if m.ctx.Err() != nil {
			return false
		}
		if !ingest.IsSupportedImage(f.Name) {
			continue
		}

		tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("orbe-drive-%d-%s", userID, f.ID))
		if err := client.Download(m.ctx, f.ID, tmpPath); err != nil {
			log.Printf("photosync[user %d]: download %s (%s): %v", userID, f.Name, f.ID, err)
			continue
		}

		skipped, photo, err := ingest.ProcessNamedFile(tmpPath, f.Name, m.db, m.store, m.geocoder, &uid)
		os.Remove(tmpPath)
		if err != nil {
			log.Printf("photosync[user %d]: process %s: %v", userID, f.Name, err)
			continue
		}
		if !skipped {
			log.Printf("photosync[user %d]: ingested %s", userID, f.Name)
			ingested++
			if m.events != nil {
				select {
				case m.events <- photo:
				default:
				}
			}
		}
	}

	if nextToken != "" && nextToken != account.PageToken {
		if err := db.SetDrivePageToken(m.db, userID, nextToken); err != nil {
			log.Printf("photosync[user %d]: save page token: %v", userID, err)
		}
	}

	// Persist a refreshed OAuth token so we don't lose access between restarts.
	if tok, err := client.Token(); err == nil && account.TokenJSON != nil {
		if marshaled, mErr := drive.MarshalToken(tok); mErr == nil && marshaled != *account.TokenJSON {
			if err := db.SetDriveToken(m.db, userID, marshaled); err != nil {
				log.Printf("photosync[user %d]: persist refreshed token: %v", userID, err)
			}
		}
	}

	_ = db.SetDriveSyncStatus(m.db, userID, "")
	if ingested > 0 || len(files) > 0 {
		log.Printf("photosync[user %d]: sync complete — %d ingested, %d seen", userID, ingested, len(files))
	}
	return true
}

func (m *Manager) buildClient(a *db.DriveAccount) (*drive.Client, error) {
	cfg, err := drive.ConfigFromJSON([]byte(*a.CredentialsJSON), "")
	if err != nil {
		return nil, err
	}
	tok, err := drive.ParseToken([]byte(*a.TokenJSON))
	if err != nil {
		return nil, err
	}
	return drive.NewClient(m.ctx, cfg, tok, *a.FolderID)
}
