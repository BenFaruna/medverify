package assistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benfaruna/medverify/internal/llm"
	"github.com/benfaruna/medverify/internal/platform/auth"
)

func conversationRouter(handler *HTTPHandler) http.Handler {
	router := chi.NewRouter()
	router.Use(auth.APIKey(&testAPIKeyStore{key: testAPIKey}))
	router.Get("/v1/conversations", handler.ListConversations)
	router.Patch("/v1/conversations/{id}", handler.UpdateConversation)
	router.Delete("/v1/conversations/{id}", handler.DeleteConversation)
	return router
}

func newConversationHandler(t *testing.T, store *fakeConversationStore, eraser *fakeEraser) *HTTPHandler {
	t.Helper()
	scans := &fakeScans{scanned: scannedFixture()}
	service := newTestService(t, llm.NewFake(), &fakeTranscriptStore{}, scans, &fakeSearcher{})
	return NewHTTPHandler(HTTPOptions{
		Service:       service,
		Conversations: newConversationService(t, store, eraser),
	})
}

func TestListConversationsEndpointRequiresAuthentication(t *testing.T) {
	handler := newConversationHandler(t, newFakeConversationStore(), &fakeEraser{})
	response := httptest.NewRecorder()
	conversationRouter(handler).ServeHTTP(response,
		httptest.NewRequest(http.MethodGet, "/v1/conversations", nil))
	assert.Equal(t, http.StatusUnauthorized, response.Code)
}

func TestListConversationsEndpointReturnsTenantConversations(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{
		ID: scanID.String(), Title: "Paracetamol", Status: "completed",
		Verdict: "consistent_with_records", Archived: true,
	}
	store.clientKeys[scanID] = testTenantKey
	handler := newConversationHandler(t, store, &fakeEraser{})

	request := httptest.NewRequest(http.MethodGet, "/v1/conversations?archived=true", nil)
	request.Header.Set(auth.HeaderAPIKey, testAPIKey)
	response := httptest.NewRecorder()
	conversationRouter(handler).ServeHTTP(response, request)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body ConversationList
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Len(t, body.Conversations, 1)
	assert.Equal(t, scanID.String(), body.Conversations[0].ID)
	assert.True(t, store.lastFilter)
}

func TestListConversationsRejectsABadArchivedFilter(t *testing.T) {
	handler := newConversationHandler(t, newFakeConversationStore(), &fakeEraser{})
	request := httptest.NewRequest(http.MethodGet, "/v1/conversations?archived=maybe", nil)
	request.Header.Set(auth.HeaderAPIKey, testAPIKey)
	response := httptest.NewRecorder()
	conversationRouter(handler).ServeHTTP(response, request)
	assert.Equal(t, http.StatusBadRequest, response.Code)
}

func TestUpdateConversationArchivesAndRestores(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String(), Title: "Paracetamol"}
	store.clientKeys[scanID] = testTenantKey
	handler := newConversationHandler(t, store, &fakeEraser{})
	router := conversationRouter(handler)

	for _, payload := range []struct {
		body     string
		archived bool
	}{
		{`{"archived":true}`, true},
		{`{"archived":false}`, false},
	} {
		request := httptest.NewRequest(http.MethodPatch, "/v1/conversations/"+scanID.String(), strings.NewReader(payload.body))
		request.Header.Set(auth.HeaderAPIKey, testAPIKey)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)

		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var summary ConversationSummary
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &summary))
		assert.Equal(t, payload.archived, summary.Archived)
	}
}

func TestUpdateConversationRejectsBadBodies(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String()}
	store.clientKeys[scanID] = testTenantKey
	handler := newConversationHandler(t, store, &fakeEraser{})

	for _, body := range []string{`{}`, `{"archived":null}`, `not json`, `{"archived":true,"extra":1}`} {
		request := httptest.NewRequest(http.MethodPatch, "/v1/conversations/"+scanID.String(), strings.NewReader(body))
		request.Header.Set(auth.HeaderAPIKey, testAPIKey)
		response := httptest.NewRecorder()
		conversationRouter(handler).ServeHTTP(response, request)
		assert.Equal(t, http.StatusBadRequest, response.Code, body)
	}
}

func TestUpdateConversationReturnsNotFoundForAnotherTenant(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String()}
	store.clientKeys[scanID] = "client:2"
	handler := newConversationHandler(t, store, &fakeEraser{})

	request := httptest.NewRequest(http.MethodPatch, "/v1/conversations/"+scanID.String(), strings.NewReader(`{"archived":true}`))
	request.Header.Set(auth.HeaderAPIKey, testAPIKey)
	response := httptest.NewRecorder()
	conversationRouter(handler).ServeHTTP(response, request)
	assert.Equal(t, http.StatusNotFound, response.Code)
}

func TestDeleteConversationErasesThePack(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String()}
	store.clientKeys[scanID] = testTenantKey
	eraser := &fakeEraser{}
	handler := newConversationHandler(t, store, eraser)

	request := httptest.NewRequest(http.MethodDelete, "/v1/conversations/"+scanID.String(), nil)
	request.Header.Set(auth.HeaderAPIKey, testAPIKey)
	response := httptest.NewRecorder()
	conversationRouter(handler).ServeHTTP(response, request)

	assert.Equal(t, http.StatusNoContent, response.Code)
	assert.Equal(t, []uuid.UUID{scanID}, eraser.calls)
}

func TestDeleteConversationReturnsNotFoundForAnotherTenant(t *testing.T) {
	store := newFakeConversationStore()
	scanID := uuid.New()
	store.summaries[scanID] = ConversationSummary{ID: scanID.String()}
	store.clientKeys[scanID] = "client:2"
	eraser := &fakeEraser{}
	handler := newConversationHandler(t, store, eraser)

	request := httptest.NewRequest(http.MethodDelete, "/v1/conversations/"+scanID.String(), nil)
	request.Header.Set(auth.HeaderAPIKey, testAPIKey)
	response := httptest.NewRecorder()
	conversationRouter(handler).ServeHTTP(response, request)

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.Empty(t, eraser.calls)
}

func TestConversationEndpointsRejectABadID(t *testing.T) {
	handler := newConversationHandler(t, newFakeConversationStore(), &fakeEraser{})
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		request := httptest.NewRequest(method, "/v1/conversations/not-a-uuid", strings.NewReader(`{"archived":true}`))
		request.Header.Set(auth.HeaderAPIKey, testAPIKey)
		response := httptest.NewRecorder()
		conversationRouter(handler).ServeHTTP(response, request)
		assert.Equal(t, http.StatusBadRequest, response.Code)
	}
}

func TestConversationServiceIsOptionalForOlderHandlers(t *testing.T) {
	scans := &fakeScans{scanned: scannedFixture()}
	service := newTestService(t, llm.NewFake(), &fakeTranscriptStore{}, scans, &fakeSearcher{})
	handler := NewHTTPHandler(HTTPOptions{Service: service})
	request := httptest.NewRequest(http.MethodGet, "/v1/conversations", nil)
	request.Header.Set(auth.HeaderAPIKey, testAPIKey)
	response := httptest.NewRecorder()
	conversationRouter(handler).ServeHTTP(response, request)
	assert.Equal(t, http.StatusInternalServerError, response.Code)
}
