package p18

type T18 struct {
	Field int
}

type I18 interface {
	Method() int
}

func F18() int { return 18 }

func (t T18) Method() int { return t.Field }
