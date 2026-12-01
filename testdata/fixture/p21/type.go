package p21

type T21 struct {
	Field int
}

type I21 interface {
	Method() int
}

func F21() int { return 21 }

func (t T21) Method() int { return t.Field }
