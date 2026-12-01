package p14

type T14 struct {
	Field int
}

type I14 interface {
	Method() int
}

func F14() int { return 14 }

func (t T14) Method() int { return t.Field }
