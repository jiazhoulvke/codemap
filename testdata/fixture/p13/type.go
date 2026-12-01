package p13

type T13 struct {
	Field int
}

type I13 interface {
	Method() int
}

func F13() int { return 13 }

func (t T13) Method() int { return t.Field }
