package files

import (
	"context"
	"errors"
)

type MockRepository struct {
	Err         error
	ExistsErr   error
	Found       *bool
	ExistsCalls int
}

func NewMockRepository() Repository {
	return &MockRepository{}
}

func (r *MockRepository) Record(_ context.Context, file AcceptedFile) error {
	return r.Err
}

func (r *MockRepository) Cleanup(ctx context.Context, file AcceptedFile) error {
	return r.Err
}

func (r *MockRepository) Cancel(_ context.Context, fileID string) error {
	return r.Err
}

func (r *MockRepository) Exists(_ context.Context, fileID string) (bool, error) {
	r.ExistsCalls++
	if r.ExistsErr != nil {
		return false, r.ExistsErr
	}
	if r.Found == nil {
		return false, errors.New("no files database")
	}
	return *r.Found, nil
}
