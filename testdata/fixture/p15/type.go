package p15

type T15 struct {
	Field int
}

type I15 interface {
	Method() int
}

func F15() int { return 15 }

func (t T15) Method() int { return t.Field }
