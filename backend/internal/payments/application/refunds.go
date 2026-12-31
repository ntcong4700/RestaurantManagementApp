package application

import (
	"context"
	"time"

	dining "restaurant-management-app/internal/dining/domain"
	"restaurant-management-app/internal/payments/domain"
)

func (s *Service) CheckRefundAccess(ctx context.Context, access string) error {
	_, err := s.authorize(ctx, access, true)
	return err
}

func (s *Service) CreateRefund(ctx context.Context, access, paymentID, key string, input domain.RefundInput) (domain.RefundReceipt, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.RefundReceipt{}, err
	}
	paymentID, err = dining.NormalizeID(paymentID)
	if err != nil || !domain.ValidKey(key) {
		return domain.RefundReceipt{}, domain.ErrInvalidInput
	}
	input, err = input.Normalize()
	if err != nil {
		return domain.RefundReceipt{}, err
	}
	return s.store.CreateRefund(ctx, actor, paymentID, key, input, s.now().UTC().Truncate(time.Microsecond), s.retention)
}

func (s *Service) ListRefunds(ctx context.Context, access, paymentID string, filter domain.Filter) (domain.RefundPage, error) {
	actor, err := s.authorize(ctx, access, true)
	if err != nil {
		return domain.RefundPage{}, err
	}
	paymentID, err = dining.NormalizeID(paymentID)
	if err != nil || !filter.Valid() {
		return domain.RefundPage{}, domain.ErrInvalidInput
	}
	return s.store.ListRefunds(ctx, actor, paymentID, filter, s.now().UTC().Truncate(time.Microsecond))
}
