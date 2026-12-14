package domain

import (
	"regexp"
	"strings"
)

var (
	modelSuffix = regexp.MustCompile(`[-_ @]?(latest|[0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{8})$`)
	modelWord   = regexp.MustCompile(`[a-z]+|[0-9]+`)
)

func modelWords(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	id = strings.TrimSuffix(id[strings.LastIndexByte(id, '/')+1:], ":free")
	return strings.Join(modelWord.FindAllString(modelSuffix.ReplaceAllString(id, ""), -1), " ")
}

// ModelMatcher indexes one catalog once per list. An empty value records
// a tie, which stops the search even if a lower tier has a unique match.
type ModelMatcher struct {
	exact, ids, names map[string]string
}

func NewModelMatcher() ModelMatcher {
	return ModelMatcher{map[string]string{}, map[string]string{}, map[string]string{}}
}

func (m ModelMatcher) Add(id, name string) {
	m.exact[id] = id
	addWords(m.ids, modelWords(id), id)
	addWords(m.names, modelWords(name), id)
}

func addWords(index map[string]string, words, id string) {
	if words == "" {
		return
	}
	if prev, ok := index[words]; ok && prev != id {
		index[words] = ""
	} else {
		index[words] = id
	}
}

// Match returns the literal model key. Found with an empty key means ambiguous.
func (m ModelMatcher) Match(upstream string) (string, bool) {
	if id, ok := m.exact[upstream]; ok {
		return id, true
	}
	words := modelWords(upstream)
	if id, ok := m.ids[words]; ok {
		return id, true
	}
	id, ok := m.names[words]
	return id, ok
}
