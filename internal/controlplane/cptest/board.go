package cptest

import (
	"context"
	"slices"
	"sync"

	"remote-agents/internal/controlplane/scm"
)

// FakeBoard é o quadro de um servidor de código, com uma coluna por cartão.
type FakeBoard struct {
	boardMu sync.Mutex
	board   scm.Board
	order   []int
	cards   map[int]scm.Card
	movers  map[int]string
	closers map[int]string
	unsure  map[int]error
	// KeepsClosed imita o GitHub, em que mover o cartão não reabre a issue.
	KeepsClosed bool
	calls       int
	fail        map[string]error
	placed      []string
	onPlace     func(iid int)
	onMove      func(iid int, column string)
}

// SetBoard cria o quadro "1" com as colunas, cujo ID é o nome.
func (f *FakeBoard) SetBoard(columns ...string) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	f.board = scm.Board{ID: "1", Name: "Sprint", URL: "https://git.example.com/quadro/1"}
	for _, c := range columns {
		f.board.Columns = append(f.board.Columns, scm.Column{ID: c, Name: c})
	}
	if f.cards == nil {
		f.cards, f.movers, f.closers = map[int]scm.Card{}, map[int]string{}, map[int]string{}
	}
}

// Drag põe o cartão na coluna, como mover, que o quadro só diz em CardMover.
func (f *FakeBoard) Drag(iid int, column, mover string) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	if _, ok := f.cards[iid]; !ok {
		f.order = append(f.order, iid)
	}
	f.cards[iid], f.movers[iid] = scm.Card{IID: iid, Columns: []string{column}, Closed: f.cards[iid].Closed}, mover
}

// Close fecha a issue sem mudar a coluna, como no GitHub.
func (f *FakeBoard) Close(iid int, closer string) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	card := f.cards[iid]
	card.Closed = true
	f.cards[iid], f.closers[iid] = card, closer
}

// Reopen reabre a issue sem mudar a coluna.
func (f *FakeBoard) Reopen(iid int) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	card := f.cards[iid]
	card.Closed = false
	f.cards[iid] = card
}

// Calls é quantas vezes a plataforma usou o quadro.
func (f *FakeBoard) Calls() int {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	return f.calls
}

// RemoveCard tira o cartão do quadro.
func (f *FakeBoard) RemoveCard(iid int) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	delete(f.cards, iid)
	f.order = slices.DeleteFunc(f.order, func(n int) bool { return n == iid })
}

// FailBoard faz o método falhar; err nil o conserta.
func (f *FakeBoard) FailBoard(method string, err error) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	if f.fail == nil {
		f.fail = map[string]error{}
	}
	f.fail[method] = err
}

// FailMover faz CardMover falhar só para esse cartão; err nil o conserta.
func (f *FakeBoard) FailMover(iid int, err error) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	if f.unsure == nil {
		f.unsure = map[int]error{}
	}
	f.unsure[iid] = err
}

// OnPlace roda antes de cada PlaceCard.
func (f *FakeBoard) OnPlace(fn func(iid int)) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	f.onPlace = fn
}

// OnMove roda em cada MoveIssue aceito, que age em todos os quadros.
func (f *FakeBoard) OnMove(fn func(iid int, column string)) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	f.onMove = fn
}

func (f *FakeBoard) moved(iid int, column string) {
	f.boardMu.Lock()
	hook := f.onMove
	f.boardMu.Unlock()
	if hook != nil {
		hook(iid, column)
	}
}

// Column diz onde está o cartão.
func (f *FakeBoard) Column(iid int) string {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	if c, ok := f.cards[iid]; ok {
		return c.Columns[0]
	}
	return ""
}

// Placed são os movimentos que a plataforma fez, em ordem.
func (f *FakeBoard) Placed() []string {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	return slices.Clone(f.placed)
}

func (f *FakeBoard) read(method, id string) error {
	f.calls++
	if err := f.fail[method]; err != nil {
		return err
	}
	if id != f.board.ID {
		return scm.ErrBoardGone
	}
	return nil
}

// Boards lista o único quadro, se houver.
func (f *FakeBoard) Boards(context.Context, string, string, string) ([]scm.Board, error) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	if err := f.fail["Boards"]; err != nil || f.board.ID == "" {
		return []scm.Board{}, err
	}
	return []scm.Board{f.board}, nil
}

// Board devolve o quadro.
func (f *FakeBoard) Board(_ context.Context, _, _, _, id string) (scm.Board, error) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	return f.board, f.read("Board", id)
}

// Cards traz os cartões na ordem em que chegaram.
func (f *FakeBoard) Cards(_ context.Context, _, _, _, id, column string) ([]scm.Card, error) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	if err := f.read("Cards", id); err != nil {
		return nil, err
	}
	out := []scm.Card{}
	for _, iid := range f.order {
		if c := f.cards[iid]; column == "" || c.In(column) {
			out = append(out, c)
		}
	}
	return out, nil
}

// Card devolve um cartão.
func (f *FakeBoard) Card(_ context.Context, _, _, _, id string, iid int) (scm.Card, error) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	if err := f.read("Card", id); err != nil {
		return scm.Card{}, err
	}
	c, ok := f.cards[iid]
	if !ok {
		return scm.Card{}, scm.ErrNoCard
	}
	return c, nil
}

// PlaceCard move o cartão.
func (f *FakeBoard) PlaceCard(_ context.Context, _, _, _, id string, iid int, column string, reopen bool) (scm.Card, error) {
	f.boardMu.Lock()
	hook := f.onPlace
	f.boardMu.Unlock()
	if hook != nil {
		hook(iid)
	}
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	if err := f.read("PlaceCard", id); err != nil {
		return scm.Card{}, err
	}
	c, ok := f.cards[iid]
	if !ok {
		return scm.Card{}, scm.ErrNoCard
	}
	if _, ok := f.board.Column(column); !ok {
		return scm.Card{}, &scm.ColumnError{Column: column}
	}
	c.Columns, c.Closed = []string{column}, c.Closed && (!reopen || f.KeepsClosed)
	f.cards[iid], f.movers[iid] = c, "ana"
	f.placed = append(f.placed, column)
	return c, nil
}

// CardMover diz quem moveu por último ou, com closed, quem fechou.
func (f *FakeBoard) CardMover(_ context.Context, _, _, _, _ string, iid int, _ scm.Column, closed bool) (scm.Mover, error) {
	f.boardMu.Lock()
	defer f.boardMu.Unlock()
	f.calls++
	if err := f.unsure[iid]; err != nil {
		return scm.Mover{}, err
	}
	if closed {
		return scm.Mover{Login: f.closers[iid]}, f.fail["CardMover"]
	}
	return scm.Mover{Login: f.movers[iid]}, f.fail["CardMover"]
}
