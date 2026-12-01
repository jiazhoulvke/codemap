package p11

type Base struct{}

func (Base) Speak() string { return "base" }

type Derived struct {
	Base
}
