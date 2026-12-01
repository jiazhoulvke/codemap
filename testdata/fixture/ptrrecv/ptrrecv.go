package ptrrecv

// Store is implemented only through pointer receivers, mirroring the real
// cache.Cacher / *Memory pattern found in dpo-one-backend.
type Store interface {
	Put(key string, value int) error
	Get(key string) (int, error)
}

type MemStore struct {
	data map[string]int
}

func (m *MemStore) Put(key string, value int) error {
	m.data[key] = value
	return nil
}

func (m *MemStore) Get(key string) (int, error) {
	return m.data[key], nil
}

// ValueStore has only value-receiver methods, kept as a control case.
type ValueStore struct{}

func (ValueStore) Put(key string, value int) error { return nil }
func (ValueStore) Get(key string) (int, error)     { return 0, nil }
