package storyskip

// OMap is a JavaScript Map: iteration in insertion order; setting an existing key keeps its place.
type OMap[K comparable, V any] struct {
	keys  []K
	vals  []V
	alive []bool
	idx   map[K]int
	n     int
}

func NewOMap[K comparable, V any]() *OMap[K, V] { return &OMap[K, V]{idx: map[K]int{}} }

func (m *OMap[K, V]) Get(k K) (V, bool) {
	if i, ok := m.idx[k]; ok {
		return m.vals[i], true
	}
	var z V
	return z, false
}

func (m *OMap[K, V]) Has(k K) bool { _, ok := m.idx[k]; return ok }

func (m *OMap[K, V]) Set(k K, v V) {
	if i, ok := m.idx[k]; ok {
		m.vals[i] = v
		return
	}
	m.idx[k] = len(m.keys)
	m.keys = append(m.keys, k)
	m.vals = append(m.vals, v)
	m.alive = append(m.alive, true)
	m.n++
}

func (m *OMap[K, V]) Delete(k K) bool {
	i, ok := m.idx[k]
	if !ok {
		return false
	}
	delete(m.idx, k)
	m.alive[i] = false
	var z V
	m.vals[i] = z
	m.n--
	if len(m.keys) > 32 && m.n < len(m.keys)/2 {
		m.compact()
	}
	return true
}

func (m *OMap[K, V]) compact() {
	keys, vals, alive := make([]K, 0, m.n), make([]V, 0, m.n), make([]bool, 0, m.n)
	for i, k := range m.keys {
		if m.alive[i] {
			m.idx[k] = len(keys)
			keys, vals, alive = append(keys, k), append(vals, m.vals[i]), append(alive, true)
		}
	}
	m.keys, m.vals, m.alive = keys, vals, alive
}

func (m *OMap[K, V]) Len() int { return m.n }

// Keys is [...m.keys()] (a snapshot).
func (m *OMap[K, V]) Keys() []K {
	out := make([]K, 0, m.n)
	for i, k := range m.keys {
		if m.alive[i] {
			out = append(out, k)
		}
	}
	return out
}

// Each visits the entries in order; entries added during the walk are visited too, as in JavaScript.
func (m *OMap[K, V]) Each(f func(K, V)) {
	for i := 0; i < len(m.keys); i++ {
		if m.alive[i] {
			f(m.keys[i], m.vals[i])
		}
	}
}

func (m *OMap[K, V]) Clone() *OMap[K, V] {
	c := NewOMap[K, V]()
	m.Each(func(k K, v V) { c.Set(k, v) })
	return c
}

// OSet is a JavaScript Set.
type OSet[K comparable] struct{ m *OMap[K, struct{}] }

func NewOSet[K comparable](xs ...K) *OSet[K] {
	s := &OSet[K]{m: NewOMap[K, struct{}]()}
	for _, x := range xs {
		s.Add(x)
	}
	return s
}
func (s *OSet[K]) Add(k K)         { s.m.Set(k, struct{}{}) }
func (s *OSet[K]) Has(k K) bool    { return s.m.Has(k) }
func (s *OSet[K]) Delete(k K) bool { return s.m.Delete(k) }
func (s *OSet[K]) Len() int        { return s.m.Len() }
func (s *OSet[K]) Values() []K     { return s.m.Keys() }
func (s *OSet[K]) Clone() *OSet[K] { return &OSet[K]{m: s.m.Clone()} }
func (s *OSet[K]) Each(f func(K))  { s.m.Each(func(k K, _ struct{}) { f(k) }) }
