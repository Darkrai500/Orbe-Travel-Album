package db

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// Trip represents a travel trip.
type Trip struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	StartDate    *string `json:"start_date"`
	EndDate      *string `json:"end_date"`
	CoverPhotoID *int64  `json:"cover_photo_id"`
	AddedBy      *int64  `json:"added_by"`
}

// Photo represents a single photo and its metadata.
type Photo struct {
	ID         int64    `json:"id"`
	SourceID   string   `json:"source_id"`
	Filename   string   `json:"filename"`
	TakenAt    *string  `json:"taken_at"`
	Lat        *float64 `json:"lat"`
	Lng        *float64 `json:"lng"`
	Alt        *float64 `json:"alt"`
	CountryISO *string  `json:"country_iso"`
	Place      *string  `json:"place"`
	Caption    *string  `json:"caption"`
	TripID     *int64   `json:"trip_id"`
	Blurhash   *string  `json:"blurhash"`
	Width      *int64   `json:"width"`
	Height     *int64   `json:"height"`
	URLThumb   *string  `json:"url_thumb"`
	URLMedium  *string  `json:"url_medium"`
	URLFull    *string  `json:"url_full"`
	AddedBy    *int64   `json:"added_by"`
	CreatedAt  string   `json:"created_at"`
}

// PhotoPatch holds the fields that can be updated via PATCH /photos/{id}.
// A nil pointer means "leave unchanged".
type PhotoPatch struct {
	Lat     *float64
	Lng     *float64
	Caption *string
}

// PhotoFilter holds optional query filters for ListPhotos.
type PhotoFilter struct {
	TripID     *int64
	CountryISO *string
	// BBox: [minLat, minLng, maxLat, maxLng]
	BBox *[4]float64
}

const photoColumns = `id, source_id, filename, taken_at, lat, lng, alt,
	country_iso, place, caption, trip_id, blurhash, width, height,
	url_thumb, url_medium, url_full, added_by, created_at`

// rowScanner is satisfied by both *sql.Row and *sql.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

// --- Photos ---

func InsertPhoto(db *sql.DB, p *Photo) (int64, error) {
	var id int64
	err := db.QueryRow(`
		INSERT INTO photos
			(source_id, filename, taken_at, lat, lng, alt,
			 country_iso, place, caption, trip_id, blurhash, width, height,
			 url_thumb, url_medium, url_full, added_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
		RETURNING id
	`,
		p.SourceID, p.Filename, p.TakenAt, p.Lat, p.Lng, p.Alt,
		p.CountryISO, p.Place, p.Caption, p.TripID, p.Blurhash,
		p.Width, p.Height, p.URLThumb, p.URLMedium, p.URLFull, p.AddedBy,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert photo: %w", err)
	}
	return id, nil
}

func GetPhotoBySourceID(db *sql.DB, sourceID string) (*Photo, error) {
	row := db.QueryRow(`SELECT `+photoColumns+` FROM photos WHERE source_id = $1`, sourceID)
	p, err := scanPhoto(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return p, err
}

func GetPhotoByID(db *sql.DB, id int64) (*Photo, error) {
	row := db.QueryRow(`SELECT `+photoColumns+` FROM photos WHERE id = $1`, id)
	p, err := scanPhoto(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return p, err
}

func ListPhotos(db *sql.DB, f PhotoFilter) ([]*Photo, error) {
	q := `SELECT ` + photoColumns + ` FROM photos WHERE 1=1`
	var args []any
	ph := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}

	if f.TripID != nil {
		q += ` AND trip_id = ` + ph(*f.TripID)
	}
	if f.CountryISO != nil {
		q += ` AND country_iso = ` + ph(*f.CountryISO)
	}
	if f.BBox != nil {
		q += ` AND lat BETWEEN ` + ph(f.BBox[0]) + ` AND ` + ph(f.BBox[2]) +
			` AND lng BETWEEN ` + ph(f.BBox[1]) + ` AND ` + ph(f.BBox[3])
	}
	q += ` ORDER BY taken_at ASC`

	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("list photos: %w", err)
	}
	defer rows.Close()

	var photos []*Photo
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		photos = append(photos, p)
	}
	return photos, rows.Err()
}

// PatchPhoto updates the editable fields of a photo. A nil pointer means
// "leave this field unchanged". To clear a field, pass a pointer to zero value.
func PatchPhoto(db *sql.DB, id int64, patch PhotoPatch) error {
	var clauses []string
	var args []any
	set := func(col string, v any) {
		args = append(args, v)
		clauses = append(clauses, col+" = $"+strconv.Itoa(len(args)))
	}

	if patch.Lat != nil {
		set("lat", *patch.Lat)
	}
	if patch.Lng != nil {
		set("lng", *patch.Lng)
	}
	if patch.Caption != nil {
		set("caption", *patch.Caption)
	}
	if len(clauses) == 0 {
		return nil
	}

	args = append(args, id)
	_, err := db.Exec(
		`UPDATE photos SET `+strings.Join(clauses, ", ")+` WHERE id = $`+strconv.Itoa(len(args)),
		args...,
	)
	if err != nil {
		return fmt.Errorf("patch photo %d: %w", id, err)
	}
	return nil
}

// UpdatePhotoLocation overwrites the geocoded country and place of a photo.
// Used by the re-geocode backfill after changing the geocoding strategy. A nil
// pointer writes SQL NULL (clearing the column).
func UpdatePhotoLocation(db *sql.DB, id int64, countryISO, place *string) error {
	_, err := db.Exec(
		`UPDATE photos SET country_iso = $1, place = $2 WHERE id = $3`,
		countryISO, place, id,
	)
	if err != nil {
		return fmt.Errorf("update photo location %d: %w", id, err)
	}
	return nil
}

// --- Trips ---

func InsertTrip(db *sql.DB, t *Trip) (int64, error) {
	var id int64
	err := db.QueryRow(
		`INSERT INTO trips (name, start_date, end_date, added_by) VALUES ($1, $2, $3, $4) RETURNING id`,
		t.Name, t.StartDate, t.EndDate, t.AddedBy,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert trip: %w", err)
	}
	return id, nil
}

func ListTrips(db *sql.DB) ([]*Trip, error) {
	rows, err := db.Query(`
		SELECT id, name, start_date, end_date, cover_photo_id, added_by
		FROM trips ORDER BY start_date ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list trips: %w", err)
	}
	defer rows.Close()

	var trips []*Trip
	for rows.Next() {
		var t Trip
		var startDate, endDate sql.NullString
		var coverPhotoID, addedBy sql.NullInt64
		if err := rows.Scan(&t.ID, &t.Name, &startDate, &endDate, &coverPhotoID, &addedBy); err != nil {
			return nil, err
		}
		if startDate.Valid {
			t.StartDate = &startDate.String
		}
		if endDate.Valid {
			t.EndDate = &endDate.String
		}
		if coverPhotoID.Valid {
			t.CoverPhotoID = &coverPhotoID.Int64
		}
		if addedBy.Valid {
			t.AddedBy = &addedBy.Int64
		}
		trips = append(trips, &t)
	}
	return trips, rows.Err()
}

func SetTripCover(db *sql.DB, tripID, photoID int64) error {
	_, err := db.Exec(`UPDATE trips SET cover_photo_id = $1 WHERE id = $2`, photoID, tripID)
	return err
}

// --- scan helpers ---

func scanPhoto(s rowScanner) (*Photo, error) {
	var p Photo
	var (
		takenAt                      sql.NullString
		lat, lng, alt                sql.NullFloat64
		countryISO, place, caption   sql.NullString
		tripID                       sql.NullInt64
		blurhash                     sql.NullString
		width, height                sql.NullInt64
		urlThumb, urlMedium, urlFull sql.NullString
		addedBy                      sql.NullInt64
	)
	err := s.Scan(
		&p.ID, &p.SourceID, &p.Filename,
		&takenAt, &lat, &lng, &alt,
		&countryISO, &place, &caption, &tripID,
		&blurhash, &width, &height,
		&urlThumb, &urlMedium, &urlFull,
		&addedBy, &p.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	if takenAt.Valid {
		p.TakenAt = &takenAt.String
	}
	if lat.Valid {
		p.Lat = &lat.Float64
	}
	if lng.Valid {
		p.Lng = &lng.Float64
	}
	if alt.Valid {
		p.Alt = &alt.Float64
	}
	if countryISO.Valid {
		p.CountryISO = &countryISO.String
	}
	if place.Valid {
		p.Place = &place.String
	}
	if caption.Valid {
		p.Caption = &caption.String
	}
	if tripID.Valid {
		p.TripID = &tripID.Int64
	}
	if blurhash.Valid {
		p.Blurhash = &blurhash.String
	}
	if width.Valid {
		p.Width = &width.Int64
	}
	if height.Valid {
		p.Height = &height.Int64
	}
	if urlThumb.Valid {
		p.URLThumb = &urlThumb.String
	}
	if urlMedium.Valid {
		p.URLMedium = &urlMedium.String
	}
	if urlFull.Valid {
		p.URLFull = &urlFull.String
	}
	if addedBy.Valid {
		p.AddedBy = &addedBy.Int64
	}
	return &p, nil
}
