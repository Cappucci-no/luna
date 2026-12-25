package user

import (
	"errors"
	"strconv"
	"sync"
)

var (
	// ErrNotFound reports a missing user.
	ErrNotFound = errors.New("user not found")
	// ErrDuplicate reports an email already in use.
	ErrDuplicate = errors.New("user already exists")
)

// A User is the public representation of a stored user.
type User struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Store keeps the example's users in memory. Its zero value is ready to use.
type Store struct {
	mu    sync.RWMutex
	users map[string]User
}

// Find looks up a user by its decimal ID.
//
//	found, err := users.Find("1")
func (s *Store) Find(id string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	u, ok := s.users[id]
	if !ok {
		return User{}, ErrNotFound
	}

	return u, nil
}

// Create checks email uniqueness and inserts the user under one lock.
//
//	created, err := users.Create(name, email)
func (s *Store) Create(name, email string) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, u := range s.users {
		if u.Email == email {
			return User{}, ErrDuplicate
		}
	}

	u := User{ID: strconv.Itoa(len(s.users) + 1), Name: name, Email: email}
	if s.users == nil {
		s.users = make(map[string]User)
	}
	s.users[u.ID] = u

	return u, nil
}
