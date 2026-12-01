package p20

type T20 struct {
	Field int
}

type I20 interface {
	Method() int
}

func F20() int { return 20 }

func (t T20) Method() int { return t.Field }
