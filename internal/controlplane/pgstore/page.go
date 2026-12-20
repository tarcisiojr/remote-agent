package pgstore

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	cp "remote-agents/internal/controlplane"
)

// pageTable diz como paginar uma tabela: só entram na consulta as colunas
// escritas aqui, nunca um nome vindo de fora.
type pageTable struct {
	columns map[string]string // campo do filtro → coluna
	at, id  string            // ordenação; id desempata
	numeric bool              // o ID é um número
}

var (
	auditPages = pageTable{
		columns: map[string]string{"actorId": "actor_id", "actor": "actor", "action": "action", "target": "target", "at": "at"},
		at:      "at", id: "id", numeric: true,
	}
	taskPages = pageTable{
		columns: map[string]string{
			"state": "state", "sandboxId": "sandbox_id", "triggerId": "trigger_id", "project": "project", "title": "title", "createdAt": "created_at",
		},
		at: "created_at", id: "id",
	}
)

var sqlOps = map[cp.FilterOp]string{cp.OpEq: "=", cp.OpGt: ">", cp.OpGte: ">=", cp.OpLt: "<", cp.OpLte: "<="}

var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// build monta o WHERE, a ordem e o limite, continuando a numeração de args.
func (p pageTable) build(q cp.PageQuery, args []any) (string, []any, error) {
	var where strings.Builder
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	where.WriteString("true")
	for _, f := range q.Filters {
		col, ok := p.columns[f.Field]
		if !ok {
			return "", nil, fmt.Errorf("%w: filtro desconhecido: %s", cp.ErrInvalidInput, f.Field)
		}
		switch f.Op {
		case cp.OpIn:
			list := make([]string, 0, len(f.Values))
			for _, v := range f.Values {
				list = append(list, arg(v))
			}
			where.WriteString(" AND " + col + " IN (" + strings.Join(list, ", ") + ")")
		case cp.OpLike:
			text, _ := f.Values[0].(string)
			where.WriteString(" AND " + col + " ILIKE " + arg("%"+likeEscaper.Replace(text)+"%"))
		default:
			where.WriteString(" AND " + col + " " + sqlOps[f.Op] + " " + arg(f.Values[0]))
		}
	}
	dir, after := "DESC", "<"
	if q.Asc {
		dir, after = "ASC", ">"
	}
	if q.After != nil {
		var id any = q.After.ID
		if p.numeric {
			n, err := strconv.ParseInt(q.After.ID, 10, 64)
			if err != nil {
				return "", nil, fmt.Errorf("%w: posição desconhecida", cp.ErrInvalidInput)
			}
			id = n
		}
		fmt.Fprintf(&where, " AND (%s, %s) %s (%s, %s)", p.at, p.id, after, arg(q.After.At), arg(id))
	}
	fmt.Fprintf(&where, " ORDER BY %s %s, %s %s LIMIT %s", p.at, dir, p.id, dir, arg(q.Limit))
	return where.String(), args, nil
}

// PageAudit traz um trecho da auditoria.
func (s *Store) PageAudit(ctx context.Context, q cp.PageQuery) ([]cp.AuditEntry, error) {
	rest, args, err := auditPages.build(q, nil)
	if err != nil {
		return nil, err
	}
	out, err := s.audit(ctx, rest, args...)
	return out, mapErr(err)
}

// PageTasks traz um trecho das tarefas. O estado é calculado antes dos filtros,
// para que eles vejam o mesmo valor que a pessoa.
func (s *Store) PageTasks(ctx context.Context, ownerID string, q cp.PageQuery) ([]cp.Task, error) {
	rest, args, err := taskPages.build(q, []any{ownerID})
	if err != nil {
		return nil, err
	}
	cols := strings.Replace(taskCols, "state,", `CASE WHEN state = 'running' AND NOT EXISTS
		(SELECT 1 FROM sandboxes s WHERE s.id = sandbox_id) THEN 'stopped' ELSE state END AS state,`, 1)
	cols = strings.Replace(cols, "owner_id::text", "owner_id::text AS owner_id", 1)
	out, err := s.collectTasks(ctx, "SELECT "+strings.Replace(taskCols, "owner_id::text", "owner_id", 1)+
		" FROM (SELECT "+cols+" FROM tasks) t WHERE ($1 = '' OR owner_id = $1) AND "+rest, args...)
	return out, mapErr(err)
}
