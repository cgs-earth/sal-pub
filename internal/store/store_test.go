package store

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// inboxWithNote creates an actor whose inbox holds note id by author.
func inboxWithNote(t *testing.T, s *Store, id, author string) *Actor {
	t.Helper()
	ctx := context.Background()
	username := "u" + strings.ToLower(rand.Text())[:12]
	a, err := s.CreateActor(ctx, &Actor{
		KeycloakSubject: rand.Text(), Username: username, ActorURI: uniqueID(),
		PublicKeyID: uniqueID(), PublicKeyPEM: "PEM", PrivateKeyPEM: "PEM",
	})
	require.NoError(t, err)
	require.NoError(t, s.AddInboxNote(ctx, a.ID, InboxNote{
		ObjectID: id, AttributedTo: author, Content: "before", Published: time.Now(),
	}))
	return a
}

func TestUpdateInboxNotesByAuthor(t *testing.T) {
	s, ctx, id, author := testStore(t), context.Background(), uniqueID(), uniqueID()
	a := inboxWithNote(t, s, id, author)
	require.NoError(t, s.UpdateInboxNotes(ctx, id, author, "after"))
	notes, err := s.ListInboxNotes(ctx, a.ID, 10)
	require.NoError(t, err)
	require.Len(t, notes, 1)
	assert.Equal(t, "after", notes[0].Content)
}

func TestUpdateInboxNotesIgnoresOtherAuthor(t *testing.T) {
	s, ctx, id := testStore(t), context.Background(), uniqueID()
	a := inboxWithNote(t, s, id, uniqueID())
	require.NoError(t, s.UpdateInboxNotes(ctx, id, uniqueID(), "after"))
	notes, err := s.ListInboxNotes(ctx, a.ID, 10)
	require.NoError(t, err)
	require.Len(t, notes, 1)
	assert.Equal(t, "before", notes[0].Content)
}

func TestDeleteInboxNotesByAuthor(t *testing.T) {
	s, ctx, id, author := testStore(t), context.Background(), uniqueID(), uniqueID()
	a := inboxWithNote(t, s, id, author)
	require.NoError(t, s.DeleteInboxNotes(ctx, id, author))
	notes, err := s.ListInboxNotes(ctx, a.ID, 10)
	require.NoError(t, err)
	assert.Empty(t, notes)
}

func TestDeleteInboxNotesIgnoresOtherAuthor(t *testing.T) {
	s, ctx, id := testStore(t), context.Background(), uniqueID()
	a := inboxWithNote(t, s, id, uniqueID())
	require.NoError(t, s.DeleteInboxNotes(ctx, id, uniqueID()))
	notes, err := s.ListInboxNotes(ctx, a.ID, 10)
	require.NoError(t, err)
	assert.Len(t, notes, 1)
}
