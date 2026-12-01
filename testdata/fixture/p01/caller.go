package p01

import (
	"fmt"

	"example.com/fixture/p00"
)

func Call() string {
	g := p00.New("hi")
	fmt.Println(g.Greet())
	return g.Greet()
}
