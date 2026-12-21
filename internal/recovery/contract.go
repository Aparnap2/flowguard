package recovery

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/Aparnap2/flowguard/internal/domain"
	"github.com/Aparnap2/flowguard/internal/storage"
)

// ContractStore is the persistence surface needed to validate that an
// operation's contract still exists and has a usable version.
type ContractStore interface {
	GetContract(ctx context.Context, id uuid.UUID) (domain.Contract, error)
	GetLatestContractVersion(ctx context.Context, contractID uuid.UUID) (domain.ContractVersion, error)
}

// StoreContractResolver validates contracts through PostgreSQL. It fails closed
// when a referenced contract or version is missing.
type StoreContractResolver struct {
	store ContractStore
}

// NewStoreContractResolver constructs a StoreContractResolver.
func NewStoreContractResolver(store ContractStore) *StoreContractResolver {
	return &StoreContractResolver{store: store}
}

// ContractVersionForOperation reports whether the operation's contract is
// valid and returns its current version ID.
func (r *StoreContractResolver) ContractVersionForOperation(ctx context.Context, op domain.BusinessOperation) (bool, *uuid.UUID, error) {
	if op.ContractID == nil {
		return true, nil, nil
	}
	if _, err := r.store.GetContract(ctx, *op.ContractID); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return false, nil, nil
		}
		return false, nil, err
	}
	v, err := r.store.GetLatestContractVersion(ctx, *op.ContractID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return false, nil, nil
		}
		return false, nil, err
	}
	id := v.ID
	return true, &id, nil
}
