package desk

// The desk reads the inventory here, and nowhere else (ADR 0086): SELECT-only queries over
// objects and relations. The inventory is written by internal/reconcile alone.

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Device is a device of the inventory as a form offers it and a ticket keeps it: four
// values, and the identifier of the object.
type Device struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Model  string `json:"model"`
	OS     string `json:"os"`
	Serial string `json:"serial"`
}

// canonical is the copy a ticket keeps of a device.
func (d Device) canonical() map[string]any {
	return map[string]any{"id": d.ID, "name": d.Name, "model": d.Model, "os": d.OS, "serial": d.Serial}
}

// Person is a person of the inventory as the search of colleagues shows them.
type Person struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Queryer is the pool or a transaction.
type Queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Inventory is what the desk reads of the inventory. The default reads the database.
type Inventory interface {
	// Devices lists the devices the person with this address uses, by name.
	Devices(ctx context.Context, q Queryer, email string) ([]Device, error)
	// Offered returns the device when it is one of those Devices lists, nil otherwise,
	// whatever the reason.
	Offered(ctx context.Context, q Queryer, email, id string) (*Device, error)
	// People finds people by part of their name or address.
	People(ctx context.Context, q Queryer, text string) ([]Person, error)
}

// Limits of the search of people.
const (
	MinSearch  = 3
	MaxPeople  = 10
	maxDevices = 200
)

// sqlInventory reads the inventory from the database.
type sqlInventory struct{}

// deviceSelect picks the four values only. A device is offered when it is active and its
// current used_by relation leads to an active person with the address; several persons
// with one address are one.
const deviceSelect = `
SELECT d.id::text, d.display,
       coalesce(d.attrs->>'model', ''), btrim(coalesce(d.attrs->>'os_name', '') || ' ' || coalesce(d.attrs->>'os_version', '')),
       coalesce(d.attrs->>'serial', '')
FROM objects d
WHERE d.type = 'device' AND d.status = 'active'
  AND EXISTS (
    SELECT 1 FROM relations r JOIN objects p ON p.id = r.to_id
    WHERE r.from_id = d.id AND r.type = 'used_by' AND upper_inf(r.valid)
      AND p.type = 'person' AND p.status = 'active'
      AND lower(btrim(p.attrs->>'email')) = $1)`

func (sqlInventory) Devices(ctx context.Context, q Queryer, email string) ([]Device, error) {
	return queryDevices(ctx, q, deviceSelect+` ORDER BY d.display, d.id LIMIT `+fmt.Sprint(maxDevices), normalise(email))
}

func (sqlInventory) Offered(ctx context.Context, q Queryer, email, id string) (*Device, error) {
	if !uuidPattern.MatchString(id) {
		return nil, nil
	}
	got, err := queryDevices(ctx, q, deviceSelect+` AND d.id = $2::uuid`, normalise(email), strings.ToLower(id))
	if err != nil || len(got) == 0 {
		return nil, err
	}
	return &got[0], nil
}

func queryDevices(ctx context.Context, q Queryer, sql string, args ...any) ([]Device, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("desk: devices: %w", err)
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.Name, &d.Model, &d.OS, &d.Serial); err != nil {
			return nil, fmt.Errorf("desk: devices: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("desk: devices: %w", err)
	}
	return out, nil
}

func (sqlInventory) People(ctx context.Context, q Queryer, text string) ([]Person, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if len([]rune(text)) < MinSearch {
		return nil, nil
	}
	rows, err := q.Query(ctx, `
SELECT name, email FROM (
  SELECT DISTINCT coalesce(nullif(attrs->>'name', ''), display) AS name, lower(btrim(attrs->>'email')) AS email
  FROM objects
  WHERE type = 'person' AND status = 'active' AND btrim(coalesce(attrs->>'email', '')) <> ''
) p
WHERE strpos(lower(name), $1) > 0 OR strpos(email, $1) > 0
ORDER BY name, email
LIMIT `+fmt.Sprint(MaxPeople), text)
	if err != nil {
		return nil, fmt.Errorf("desk: people: %w", err)
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.Name, &p.Email); err != nil {
			return nil, fmt.Errorf("desk: people: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("desk: people: %w", err)
	}
	return out, nil
}

func normalise(email string) string { return strings.ToLower(strings.TrimSpace(email)) }
