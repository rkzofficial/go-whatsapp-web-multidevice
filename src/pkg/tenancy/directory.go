// Package tenancy maps authenticated subjects to the registered slots they own.
// The directory is an immutable snapshot. Only trusted provisioning code may
// build it. Subjects and slots must never be recycled across tenants.
package tenancy

import (
	"errors"
	"strings"
)

// Tenant uses an internal ID independent of the login and WhatsApp address.
type Tenant struct {
	ID      string
	Subject string
	Slots   []string
}

type Directory struct {
	subjects map[string]string
	owners   map[string]string
}

func valid(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n")
}

// New rejects ambiguous assignments before any requests can use them.
// An empty directory or a tenant without slots authorizes no device.
func New(records []Tenant) (*Directory, error) {
	d := &Directory{subjects: make(map[string]string), owners: make(map[string]string)}
	ids := make(map[string]bool)
	for _, t := range records {
		if !valid(t.ID) || !valid(t.Subject) || ids[t.ID] || d.subjects[t.Subject] != "" {
			return nil, errors.New("invalid or duplicate tenant identity")
		}
		ids[t.ID] = true
		d.subjects[t.Subject] = t.ID
		for _, slot := range t.Slots {
			if !valid(slot) || d.owners[slot] != "" {
				return nil, errors.New("invalid or duplicate tenant device")
			}
			d.owners[slot] = t.ID
		}
	}
	return d, nil
}

func (d *Directory) Known(subject string) bool {
	return d != nil && d.subjects[subject] != ""
}

func (d *Directory) Owns(subject, slot string) bool {
	return d.Known(subject) && d.subjects[subject] == d.owners[slot]
}
