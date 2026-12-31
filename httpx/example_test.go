package httpx_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/codedbyshoe/bridge/httpx"
)

type GreetInput struct {
	Name string `path:"name"`
	Loud bool   `query:"loud" default:"false"`
}

type GreetOutput struct {
	Body struct {
		Message string `json:"message"`
	}
}

func ExampleNew() {
	r := httpx.New()

	r.Get("/greet/{name}", func(ctx context.Context, in *GreetInput) (*GreetOutput, error) {
		msg := "Hello, " + in.Name
		if in.Loud {
			msg = strings.ToUpper(msg) + "!"
		}
		out := &GreetOutput{}
		out.Body.Message = msg
		return out, nil
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/greet/Bridge?loud=true", nil))

	fmt.Println(rec.Code)
	fmt.Println(rec.Body.String())
	// Output:
	// 200
	// {"message":"HELLO, BRIDGE!"}
}
