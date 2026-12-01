package p26

type T26 struct {
	Field int
}

type I26 interface {
	Method() int
}

func F26() int { return 26 }

func (t T26) Method() int { return t.Field }
