package p16

type T16 struct {
	Field int
}

type I16 interface {
	Method() int
}

func F16() int { return 16 }

func (t T16) Method() int { return t.Field }
