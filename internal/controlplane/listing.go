package controlplane

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// FilterOp é como um filtro compara o campo com os valores.
type FilterOp string

// Operadores aceitos nos filtros das listas.
const (
	OpEq   FilterOp = "eq"
	OpIn   FilterOp = "in"
	OpLike FilterOp = "like" // contém, sem diferenciar maiúsculas
	OpGt   FilterOp = "gt"
	OpGte  FilterOp = "gte"
	OpLt   FilterOp = "lt"
	OpLte  FilterOp = "lte"
)

// Filter restringe uma lista. Values são string, float64, bool ou time.Time,
// conforme o campo, e só OpIn tem mais de um.
type Filter struct {
	Field  string
	Op     FilterOp
	Values []any
}

// Match diz se v, do mesmo tipo dos valores, atende ao filtro.
func (f Filter) Match(v any) bool {
	if f.Op == OpIn {
		return slices.ContainsFunc(f.Values, func(want any) bool { return CompareValues(v, want) == 0 })
	}
	want := f.Values[0]
	if f.Op == OpLike {
		text, _ := v.(string)
		part, _ := want.(string)
		return strings.Contains(strings.ToLower(text), strings.ToLower(part))
	}
	order := CompareValues(v, want)
	switch f.Op {
	case OpGt:
		return order > 0
	case OpGte:
		return order >= 0
	case OpLt:
		return order < 0
	case OpLte:
		return order <= 0
	}
	return order == 0
}

// CompareValues ordena dois valores de um mesmo campo. Um campo ausente (nil)
// vem antes dos demais.
func CompareValues(a, b any) int {
	if a == nil || b == nil {
		return cmp.Compare(boolInt(a != nil), boolInt(b != nil))
	}
	switch b := b.(type) {
	case string:
		a, _ := a.(string)
		return cmp.Compare(a, b)
	case float64:
		a, _ := a.(float64)
		return cmp.Compare(a, b)
	case bool:
		a, _ := a.(bool)
		return cmp.Compare(boolInt(a), boolInt(b))
	case time.Time:
		a, _ := a.(time.Time)
		return a.Compare(b)
	}
	return 0
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Position é o último item já entregue de uma lista ordenada por data.
type Position struct {
	At time.Time
	ID string
}

// PageQuery pede um trecho de uma lista que cresce sem limite, sempre ordenada
// por data e, no empate, por ID.
type PageQuery struct {
	Filters []Filter
	Asc     bool // o padrão é o mais recente primeiro
	After   *Position
	Limit   int
}

// Follows diz se p vem depois da posição pedida, na ordem da consulta.
func (q PageQuery) Follows(p Position, compareID func(a, b string) int) bool {
	if q.After == nil {
		return true
	}
	order := p.At.Compare(q.After.At)
	if order == 0 {
		order = compareID(p.ID, q.After.ID)
	}
	if q.Asc {
		return order > 0
	}
	return order < 0
}
