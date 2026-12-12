package settings

import (
	"github.com/giovi321/panopticon/internal/sealing"
	"github.com/giovi321/panopticon/internal/store"
)

// Opener returns the plain value of the stored secret called name. found is
// false when no secret is stored under that name. A secret that is stored but
// cannot be opened (sealed with another key, no key, damaged) returns found
// true and an error: the key then reads as unset and unreadable, and the start
// goes on.
type Opener func(name string) (plain string, found bool, err error)

// SecretRows is the part of the store an Opener reads.
type SecretRows interface {
	Secret(name string) (store.SealedSecret, bool, error)
}

// StoreOpener builds an Opener over the secrets table. A nil sealer means the
// secrets key is not set: every stored secret is then unreadable.
func StoreOpener(s *sealing.Sealer, rows SecretRows) Opener {
	return func(name string) (string, bool, error) {
		sealed, found, err := rows.Secret(name)
		if err != nil || !found {
			return "", false, err
		}
		if s == nil {
			return "", true, sealing.ErrNoKey
		}
		v, err := s.Open(name, sealed)
		if err != nil {
			return "", true, err
		}
		return v.Reveal(), true, nil
	}
}

// secretPrefix starts the name of a variable that stands for a stored secret
// while the loader reads the config.
const secretPrefix = "panopticon-stored-secret:"
