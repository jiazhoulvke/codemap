package p27

type T27 struct {
	Field int
}

type I27 interface {
	Method() int
}

func F27() int { return 27 }

func (t T27) Method() int { return t.Field }
