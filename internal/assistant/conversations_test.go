package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeConversationStore struct {
	summaries  map[uuid.UUID]ConversationSummary
	clientKeys map[uuid.UUID]string
	listErr    error
	getErr     error
	setErr     error
	listCalls  int
	lastLimit  int
	lastFilter bool
}

func newFakeConversationStore() *fakeConversationStore {
	return &fakeConversationStore{
		summaries:  map[uuid.UUID]ConversationSummary{},
		clientKeys: map[uuid.UUID]string{},
	}
}

func (s *fakeConversationStore) ListConversations(_ context.Context, clientKey string, archivedOnly bool, limit int) ([]ConversationSummary, error) {
	s.listCalls++
	s.lastLimit = limit
	s.lastFilter = archivedOnly
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]ConversationSummary, 0, len(s.summaries))
	for id, summary := range s.summaries {
		if s.clientKeys[id] != clientKey || summary.Archived != archivedOnly {
			continue
		}
		out = append(out, summary)
	}
	return out, nil
}

func (s *fakeConversationStore) GetConversationSummary(_ context.Context, scanID uuid.UUID, clientKey string) (ConversationSummary, bool, error) {
	if s.getErr != nil {
		return ConversationSummary{}, false, s.getErr
	}
	summary, ok := s.summaries[scanID]
	if !ok || s.clientKeys[scanID] != clientKey {
		return ConversationSummary{}, false, nil
	}
	return summary, true, nil
}

func (s *fakeConversationStore) SetConversationArchived(_ context.Context, scanID uuid.UUID, clientKey string, archived bool) (ConversationSummary, bool, error) {
	if s.setErr != nil {
		return ConversationSummary{}, false, s.setErr
	}
	summary, ok := s.summaries[scanID]
	if !ok || s.clientKeys[scanID] != clientKey {
		return ConversationSummary{}, false, nil
	}
	summary.Archived = archived
	now := time.Now()
	if archived {
		summary.ArchivedAt = &now
	} else {
		summary.ArchivedAt = nil
	}
	s.summaries[scanID] = summary
	return summary, true, nil
}

type fakeEraser struct {
	calls []uuid.UUID
	err   error
}

func (e *fakeEraser) Erase(_ context.Context, scanID uuid.UUID) error {
	e.calls = append(e.calls, scanID)
	return e.err
}

func newConversationService(t *testing.T, store ConversationStore, eraser ScanEraser) *ConversationService {
	t.Helper()
	service, err := NewConversationService(ConversationServiceOptions{Store: store, Eraser: eraser, Limit: 50})
	require.NoError(t, err)
	return service
}

func TestConversationServiceListUsesTenantAndArchiveFilter(t *testing.T) {
	store := newFakeConversationStore()
	activeID := uuid.New()
	archivedID := uuid.New()
	otherID := uuid.New()
	store.summaries[activeID] = ConversationSummary{ID: activeID.String(), Title: "Active"}
	store.summaries[archivedID] = ConversationSummary{ID: archivedID.String(), Title: "Archived", Archived: true}
	store.summaries[otherID] = ConversationSummary{ID: otherID.String(), Title: "Someone else"}
	store.clientKeys[activeID] = testTenantKey
	store.clientKeys[archivedID] = testTenantKey
	store.clientKeys[otherID] = "client:2"

	service := newConversationService(t, store, &fakeEraser{})

	active, err := service.List(context.Background(), testTenantKey, false)
	require.NoError(t, err)
	require.Len(t, active.Conversations, 1)
	assert.Equal(t, activeID.String(), active.Conversations[0].ID)
	assert.Equal(t, 50, store.lastLimit)
	assert.False(t, store.lastFilter)

	archived, err := service.List(context.Background(), testTenantKey, true)
	require.NoError(t, err)
	require.Len(t, archived.Conversations, 1)
	assert.Equal(t, archivedID.String(), archived.Conversations[0].ID)
	assert.True(t, store.lastFilter)
}

func TestConversationServiceListReturnsAnEmptySlice(t *testing.T) {
	service := newConversationService(t, newFakeConversationStore(), &fakeEraser{})

	list, err := service.List(context.Background(), testTenantKey, false)
	require.NoError(t, err)
	assert.NotNil(t, list.Conversations)
	assert.Empty(t, list.Conversations)
}

func TestConversationServiceArchiveMarksAndRestores(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String()}
	store.clientKeys[scanID] = testTenantKey
	service := newConversationService(t, store, &fakeEraser{})

	archived, err := service.Archive(context.Background(), scanID, testTenantKey, true)
	require.NoError(t, err)
	assert.True(t, archived.Archived)
	assert.NotNil(t, archived.ArchivedAt)

	restored, err := service.Archive(context.Background(), scanID, testTenantKey, false)
	require.NoError(t, err)
	assert.False(t, restored.Archived)
	assert.Nil(t, restored.ArchivedAt)
}

func TestConversationServiceArchiveRejectsAnotherTenant(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String()}
	store.clientKeys[scanID] = "client:2"
	service := newConversationService(t, store, &fakeEraser{})

	_, err := service.Archive(context.Background(), scanID, testTenantKey, true)
	assert.ErrorIs(t, err, ErrConversationNotFound)
}

func TestConversationServiceDeleteChecksOwnershipBeforeErasing(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String()}
	store.clientKeys[scanID] = "client:2"
	eraser := &fakeEraser{}
	service := newConversationService(t, store, eraser)

	err := service.Delete(context.Background(), scanID, testTenantKey)
	assert.ErrorIs(t, err, ErrConversationNotFound)
	assert.Empty(t, eraser.calls, "a conversation owned by another tenant must not be erased")
}

func TestConversationServiceDeleteErasesThePack(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String()}
	store.clientKeys[scanID] = testTenantKey
	eraser := &fakeEraser{}
	service := newConversationService(t, store, eraser)

	require.NoError(t, service.Delete(context.Background(), scanID, testTenantKey))
	require.Len(t, eraser.calls, 1)
	assert.Equal(t, scanID, eraser.calls[0])
}

func TestConversationServiceDeleteReportsErasureFailure(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String()}
	store.clientKeys[scanID] = testTenantKey
	eraser := &fakeEraser{err: errors.New("storage unavailable")}
	service := newConversationService(t, store, eraser)

	err := service.Delete(context.Background(), scanID, testTenantKey)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "storage unavailable")
}

func TestProductNameFromExtracted(t *testing.T) {
	extracted, err := json.Marshal(map[string]any{
		"product_name": map[string]any{"value": "Paracetamol 500mg"},
	})
	require.NoError(t, err)
	assert.Equal(t, "Paracetamol 500mg", productNameFromExtracted(extracted))
	assert.Empty(t, productNameFromExtracted(nil))
	assert.Empty(t, productNameFromExtracted([]byte("not json")))
	assert.Empty(t, productNameFromExtracted([]byte(`{"product_name":{}}`)))
}
