package services

import (
	"context"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

// ListsService is bound to the list editor surfaces.
type ListsService struct {
	deps Deps
}

// NewListsService creates the lists service.
func NewListsService(deps Deps) *ListsService { return &ListsService{deps: deps} }

func (s *ListsService) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

// Get returns builtin and user lists.
func (s *ListsService) Get() ([]contract.List, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	lists, err := s.deps.Client.Lists(ctx)
	if err != nil {
		return nil, err
	}
	s.deps.Bus.SetLists(lists)
	return lists, nil
}

// Save stores entries for one list.
func (s *ListsService) Save(id string, entries []string) ([]contract.List, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	lists, err := s.deps.Client.SaveList(ctx, id, entries)
	if err != nil {
		return nil, err
	}
	s.deps.Bus.SetLists(lists)
	return lists, nil
}

// Reset restores all builtin lists by dropping user overrides.
func (s *ListsService) Reset() ([]contract.List, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	lists, err := s.deps.Client.Lists(ctx)
	if err != nil {
		return nil, err
	}
	for _, list := range lists {
		if !list.Builtin {
			continue
		}
		lists, err = s.deps.Client.SaveList(ctx, list.ID, nil)
		if err != nil {
			return nil, err
		}
	}
	s.deps.Bus.SetLists(lists)
	return lists, nil
}
