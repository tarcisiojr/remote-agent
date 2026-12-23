package cptest

import (
	"context"
	"fmt"
	"sync"

	"remote-agents/internal/controlplane/scm"
)

// FakeReviews é a parte de um servidor de código que o revisor usa. Guarda o que foi
// publicado, com o texto de agora de cada comentário.
type FakeReviews struct {
	mu sync.Mutex
	// Change e Files são o MR, seja qual for o número.
	Change scm.Change
	Files  []scm.FileDiff
	// Blocks diz se as conversas abertas travam o merge.
	Blocks bool
	// Maintainers são quem administra o repositório.
	Maintainers []string
	// Fails traz o erro de cada método, pelo nome.
	Fails map[string]error
	// OnFiles roda quando o diff é lido, como um push que chega no meio.
	OnFiles func(f *FakeReviews)
	Notes   map[string]string
	Lines   map[string]scm.LineComment
	next    int
}

// Set muda o servidor simulado.
func (f *FakeReviews) Set(change func(f *FakeReviews)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// Posted devolve cópias do que está publicado: os comentários do MR e os das linhas.
func (f *FakeReviews) Posted() (notes []string, lines []scm.LineComment) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := 1; i <= f.next; i++ {
		if text, ok := f.Notes[fmt.Sprint(i)]; ok {
			notes = append(notes, text)
		}
		if c, ok := f.Lines[fmt.Sprint(i)]; ok {
			lines = append(lines, c)
		}
	}
	return notes, lines
}

func (f *FakeReviews) id() string {
	f.next++
	return fmt.Sprint(f.next)
}

// GetChange devolve o MR.
func (f *FakeReviews) GetChange(_ context.Context, _, _, _ string, iid int) (scm.Change, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.Change
	c.IID = iid
	return c, f.Fails["GetChange"]
}

// ChangeFiles devolve o diff.
func (f *FakeReviews) ChangeFiles(_ context.Context, _, _, _ string, _, limit int) ([]scm.FileDiff, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.OnFiles != nil {
		f.OnFiles(f)
	}
	size := 0
	for _, file := range f.Files {
		size += len(file.Path) + len(file.Patch)
	}
	if size > limit {
		return nil, scm.ErrChangeTooLarge
	}
	return f.Files, f.Fails["ChangeFiles"]
}

// ThreadsBlockMerge devolve Blocks.
func (f *FakeReviews) ThreadsBlockMerge(context.Context, string, string, string, string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Blocks, f.Fails["ThreadsBlockMerge"]
}

// PutChangeNote guarda um comentário do MR.
func (f *FakeReviews) PutChangeNote(_ context.Context, _, _, _ string, _ int, id, text string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.Fails["PutChangeNote"]; err != nil {
		return "", err
	}
	if _, ok := f.Notes[id]; id != "" && !ok {
		return "", &scm.HTTPError{Server: "teste", Status: 404}
	}
	if id == "" {
		id = f.id()
	}
	if f.Notes == nil {
		f.Notes = map[string]string{}
	}
	f.Notes[id] = text
	return id, nil
}

// PutLineComment guarda um comentário numa linha.
func (f *FakeReviews) PutLineComment(_ context.Context, _, _, _ string, _ scm.Change, c scm.LineComment) (scm.LineComment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.Fails["PutLineComment"]; err != nil {
		return c, err
	}
	if _, ok := f.Lines[c.ID]; c.ID != "" && !ok {
		return c, &scm.HTTPError{Server: "teste", Status: 404}
	}
	if c.ID == "" {
		c.ID = f.id()
		c.Thread = "conversa-" + c.ID
	}
	if f.Lines == nil {
		f.Lines = map[string]scm.LineComment{}
	}
	f.Lines[c.ID] = c
	return c, nil
}

// Maintains diz se o usuário está em Maintainers.
func (f *FakeReviews) Maintains(_ context.Context, _, _, _, username string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.Maintainers {
		if m == username {
			return true, f.Fails["Maintains"]
		}
	}
	return false, f.Fails["Maintains"]
}
