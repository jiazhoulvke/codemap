package p17

type T17 struct {
	Field int
}

type I17 interface {
	Method() int
}

func F17() int { return 17 }

func (t T17) Method() int { return t.Field }
