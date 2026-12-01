package p29

type T29 struct {
	Field int
}

type I29 interface {
	Method() int
}

func F29() int { return 29 }

func (t T29) Method() int { return t.Field }
