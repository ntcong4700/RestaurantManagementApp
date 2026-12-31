package application

import (
	"context"

	"restaurant-management-app/internal/dining/domain"
)

func (s *Service) AddItem(ctx context.Context, access, sessionID string, input domain.AddItemInput) (domain.OrderItem, error) {
	actor, err := s.authorize(ctx, access, false)
	if err != nil {
		return domain.OrderItem{}, err
	}
	sessionID, err = domain.NormalizeID(sessionID)
	if err != nil {
		return domain.OrderItem{}, err
	}
	input, err = input.Normalize()
	if err != nil {
		return domain.OrderItem{}, err
	}
	return s.store.AddItem(ctx, actor, sessionID, input, s.currentTime())
}

func (s *Service) CancelItem(ctx context.Context, access, sessionID, itemID string, input domain.CancelInput) (domain.CancellationResult, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.CancellationResult{}, err
	}
	sessionID, err = domain.NormalizeID(sessionID)
	if err != nil {
		return domain.CancellationResult{}, err
	}
	itemID, err = domain.NormalizeID(itemID)
	if err != nil {
		return domain.CancellationResult{}, err
	}
	input, err = input.Normalize()
	if err != nil {
		return domain.CancellationResult{}, err
	}
	return s.store.CancelItem(ctx, actor, sessionID, itemID, input, s.currentTime())
}

func (s *Service) CloseSession(ctx context.Context, access, sessionID string) (domain.Session, error) {
	actor, err := s.authorize(ctx, access, false)
	if err != nil {
		return domain.Session{}, err
	}
	sessionID, err = domain.NormalizeID(sessionID)
	if err != nil {
		return domain.Session{}, err
	}
	return s.store.CloseSession(ctx, actor, sessionID, s.currentTime())
}

// MoveSession seats the guests at another table: the bill moves along unchanged.
func (s *Service) MoveSession(ctx context.Context, access, sessionID, tableID string) (domain.Session, error) {
	actor, err := s.authorize(ctx, access, false)
	if err != nil {
		return domain.Session{}, err
	}
	sessionID, err = domain.NormalizeID(sessionID)
	if err != nil {
		return domain.Session{}, err
	}
	tableID, err = domain.NormalizeID(tableID)
	if err != nil {
		return domain.Session{}, err
	}
	return s.store.MoveSession(ctx, actor, sessionID, tableID, s.currentTime())
}
