package p23

type T23 struct {
	Field int
}

type I23 interface {
	Method() int
}

func F23() int { return 23 }

func (t T23) Method() int { return t.Field }
