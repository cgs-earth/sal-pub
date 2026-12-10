package activitypub

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	vocab "github.com/go-ap/activitypub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cgs-earth/sal-pub/internal/httpsig"
	"github.com/cgs-earth/sal-pub/internal/store"
)

func TestSameHostIgnoresCase(t *testing.T) {
	assert.True(t, sameHost("https://Remote.example/notes/1", "https://remote.example/users/bob"))
}

func TestSameHostRejectsOtherHost(t *testing.T) {
	assert.False(t, sameHost("https://elsewhere.example/notes/1", "https://remote.example/users/bob"))
}

func TestSameHostRejectsRelativeURL(t *testing.T) {
	assert.False(t, sameHost("/notes/1", "/users/bob"))
}

func TestRemoteNoteAcceptsUpdateOfOwnNote(t *testing.T) {
	note := remoteCreate("https://remote.example/notes/1", "https://remote.example/users/bob").Object
	update := vocab.UpdateNew("https://remote.example/notes/1#update", note)
	got, err := remoteNote("https://remote.example/users/bob", update)
	require.NoError(t, err)
	assert.Equal(t, "https://remote.example/notes/1", got.ID.String())
}

func TestRemoteNoteRejectsUpdateOfSomeoneElsesNote(t *testing.T) {
	note := remoteCreate("https://remote.example/notes/1", "https://remote.example/users/carol").Object
	update := vocab.UpdateNew("https://remote.example/notes/1#update", note)
	_, err := remoteNote("https://remote.example/users/bob", update)
	assert.Error(t, err)
}

func TestRemoteNoteRejectsUpdateOfActor(t *testing.T) {
	person := vocab.PersonNew("https://remote.example/users/bob")
	update := vocab.UpdateNew("https://remote.example/users/bob#update", person)
	_, err := remoteNote("https://remote.example/users/bob", update)
	assert.Error(t, err)
}

// remoteSigner is a remote actor, served by a TLS test server, that signs
// requests to a local inbox.
type remoteSigner struct {
	uri string
	key *rsa.PrivateKey
}

// newRemoteSigner starts a test server serving bob's actor document and points
// s's client at it.
func newRemoteSigner(t *testing.T, s *Server) *remoteSigner {
	t.Helper()
	privatePEM, publicPEM, err := httpsig.GenerateKey()
	require.NoError(t, err)
	key, err := httpsig.ParsePrivateKey(privatePEM)
	require.NoError(t, err)

	var doc []byte
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(doc)
	}))
	t.Cleanup(ts.Close)
	uri := ts.URL + "/users/bob"
	person := vocab.PersonNew(vocab.IRI(uri))
	person.Inbox = vocab.IRI(uri + "/inbox")
	person.PublicKey = vocab.PublicKey{ID: vocab.IRI(uri + "#main-key"), Owner: vocab.IRI(uri), PublicKeyPem: publicPEM}
	doc, err = marshal(person)
	require.NoError(t, err)

	s.client = ts.Client() // the guard would refuse the test server's loopback address
	return &remoteSigner{uri: uri, key: key}
}

// note returns a new note by the signer, addressed to to.
func (rs *remoteSigner) note(content string, to ...string) *vocab.Note {
	note := vocab.ObjectNew(vocab.NoteType)
	note.ID = vocab.IRI(strings.TrimSuffix(rs.uri, "/users/bob") + "/notes/" + rand.Text())
	note.AttributedTo = vocab.IRI(rs.uri)
	note.Content = vocab.DefaultNaturalLanguage(content)
	note.Published = time.Now().UTC().Truncate(time.Second)
	for _, addr := range to {
		note.To = append(note.To, vocab.IRI(addr))
	}
	return note
}

// post delivers act, signed by the signer, to local's inbox and returns the
// response status.
func (rs *remoteSigner) post(t *testing.T, s *Server, local *store.Actor, act *vocab.Activity) int {
	t.Helper()
	act.Actor = vocab.IRI(rs.uri)
	body, err := marshal(act)
	require.NoError(t, err)

	out, err := http.NewRequest(http.MethodPost, local.ActorURI+"/inbox", bytes.NewReader(body))
	require.NoError(t, err)
	require.NoError(t, httpsig.Sign(out, rs.uri+"#main-key", rs.key, body))

	in := httptest.NewRequest(http.MethodPost, "/users/"+local.Username+"/inbox", bytes.NewReader(body))
	in.Host = out.URL.Host
	in.Header = out.Header.Clone()
	in.Header.Del("Host")
	in.SetPathValue("username", local.Username)
	w := httptest.NewRecorder()
	s.inbox(w, in)
	return w.Code
}

// localInboxActor creates a local actor in the database, with keys, to
// receive activities.
func localInboxActor(t *testing.T, s *Server) *store.Actor {
	t.Helper()
	privatePEM, publicPEM, err := httpsig.GenerateKey()
	require.NoError(t, err)
	username := "u" + strings.ToLower(rand.Text())[:12]
	a, err := s.store.CreateActor(context.Background(), &store.Actor{
		KeycloakSubject: rand.Text(), Username: username,
		ActorURI: s.baseURL + "/users/" + username, PublicKeyID: s.baseURL + "/users/" + username + "#main-key",
		PublicKeyPEM: publicPEM, PrivateKeyPEM: privatePEM,
	})
	require.NoError(t, err)
	return a
}

func inboxNotes(t *testing.T, s *Server, a *store.Actor) []store.InboxNote {
	t.Helper()
	notes, err := s.store.ListInboxNotes(context.Background(), a.ID, 10)
	require.NoError(t, err)
	return notes
}

func TestInboxUpdateReplacesRemoteNote(t *testing.T) {
	s := crudServer(t)
	local := localInboxActor(t, s)
	bob := newRemoteSigner(t, s)
	note := bob.note("<p>first</p>", local.ActorURI)
	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.CreateNew(note.ID+"#create", note)))

	note.Content = vocab.DefaultNaturalLanguage("<p>edited</p>")
	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.UpdateNew(note.ID+"#update", note)))

	notes := inboxNotes(t, s, local)
	require.Len(t, notes, 1)
	assert.Equal(t, "<p>edited</p>", notes[0].Content)
}

func TestInboxUpdateOfUnknownNoteStoresNothing(t *testing.T) {
	s := crudServer(t)
	local := localInboxActor(t, s)
	bob := newRemoteSigner(t, s)
	note := bob.note("<p>never created</p>", local.ActorURI)

	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.UpdateNew(note.ID+"#update", note)))
	assert.Empty(t, inboxNotes(t, s, local))
}

func TestInboxDeleteWithTombstoneRemovesRemoteNote(t *testing.T) {
	s := crudServer(t)
	local := localInboxActor(t, s)
	bob := newRemoteSigner(t, s)
	note := bob.note("<p>gone soon</p>", local.ActorURI)
	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.CreateNew(note.ID+"#create", note)))

	tombstone := &vocab.Tombstone{ID: note.ID, Type: vocab.TombstoneType}
	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.DeleteNew(note.ID+"#delete", tombstone)))
	assert.Empty(t, inboxNotes(t, s, local))
}

func TestInboxDeleteWithIRIRemovesRemoteNote(t *testing.T) {
	s := crudServer(t)
	local := localInboxActor(t, s)
	bob := newRemoteSigner(t, s)
	note := bob.note("<p>gone soon</p>", local.ActorURI)
	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.CreateNew(note.ID+"#create", note)))

	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.DeleteNew(note.ID+"#delete", note.ID)))
	assert.Empty(t, inboxNotes(t, s, local))
}

func TestInboxDeleteOfNoteOnAnotherHostIsIgnored(t *testing.T) {
	s := crudServer(t)
	local := localInboxActor(t, s)
	bob := newRemoteSigner(t, s)
	note := bob.note("<p>stays</p>", local.ActorURI)
	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.CreateNew(note.ID+"#create", note)))

	other := vocab.IRI("https://elsewhere.example/notes/1")
	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.DeleteNew(other+"#delete", other)))
	assert.Len(t, inboxNotes(t, s, local), 1)
}

func TestInboxDeleteRemovesRemoteReply(t *testing.T) {
	s := crudServer(t)
	local := localInboxActor(t, s)
	bob := newRemoteSigner(t, s)
	parent := publish(t, s, actorNamed("alice"), "question", []string{store.PublicAddress})
	reply := bob.note("<p>answer</p>", store.PublicAddress, local.ActorURI)
	reply.InReplyTo = vocab.IRI(s.NoteURI(parent))
	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.CreateNew(reply.ID+"#create", reply)))
	total, _ := collectionOf(t, getInteractions(s, "/notes/"+parent+"/replies", nil))
	require.Equal(t, 1, total)

	require.Equal(t, http.StatusAccepted, bob.post(t, s, local, vocab.DeleteNew(reply.ID+"#delete", reply.ID)))
	total, _ = collectionOf(t, getInteractions(s, "/notes/"+parent+"/replies", nil))
	assert.Equal(t, 0, total)
}
