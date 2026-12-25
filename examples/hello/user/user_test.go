package user

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreCreate(t *testing.T) {
	tests := []struct {
		name      string
		existing  []User
		userName  string
		email     string
		want      User
		wantCount int
		wantErr   error
	}{
		{
			name:      "first user",
			userName:  "Ada",
			email:     "ada@example.com",
			want:      User{ID: "1", Name: "Ada", Email: "ada@example.com"},
			wantCount: 1,
		},
		{
			name:      "next user",
			existing:  []User{{ID: "1", Name: "Ada", Email: "ada@example.com"}},
			userName:  "Grace",
			email:     "grace@example.com",
			want:      User{ID: "2", Name: "Grace", Email: "grace@example.com"},
			wantCount: 2,
		},
		{
			name:      "duplicate email",
			existing:  []User{{ID: "1", Name: "Ada", Email: "ada@example.com"}},
			userName:  "Another Ada",
			email:     "ada@example.com",
			wantCount: 1,
			wantErr:   ErrDuplicate,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &Store{users: make(map[string]User)}
			for _, existing := range test.existing {
				store.users[existing.ID] = existing
			}

			got, err := store.Create(test.userName, test.email)

			assert.ErrorIs(t, err, test.wantErr)
			assert.Equal(t, test.want, got)
			assert.Len(t, store.users, test.wantCount)
		})
	}
}

func TestStoreFind(t *testing.T) {
	ada := User{ID: "1", Name: "Ada", Email: "ada@example.com"}
	tests := []struct {
		name    string
		users   map[string]User
		id      string
		want    User
		wantErr error
	}{
		{name: "found", users: map[string]User{"1": ada}, id: "1", want: ada},
		{name: "missing", users: map[string]User{"1": ada}, id: "2", wantErr: ErrNotFound},
		{name: "empty store", id: "1", wantErr: ErrNotFound},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &Store{users: test.users}

			got, err := store.Find(test.id)

			assert.ErrorIs(t, err, test.wantErr)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestStoreConcurrentCreate(t *testing.T) {
	const count = 16
	store := new(Store)
	results := make(chan error, count)
	for index := range count {
		go func() {
			_, err := store.Create("Ada", "ada"+strconv.Itoa(index)+"@example.com")
			results <- err
		}()
	}
	for range count {
		require.NoError(t, <-results)
	}

	for index := range count {
		found, err := store.Find(strconv.Itoa(index + 1))
		require.NoError(t, err)
		assert.Equal(t, "Ada", found.Name)
	}
}
