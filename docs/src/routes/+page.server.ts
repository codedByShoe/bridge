import { renderCodeFrame } from '#lib/docs.server.ts';

export const prerender = true;

const HERO_SNIPPET = `r := httpx.New()
api := r.Group("/api/v1")

// Typed methods directly on *Router and *Group
api.Post("/users", createUser)

func createUser(
	ctx context.Context, in *CreateUserInput,
) (*CreateUserOutput, error) {
	user, err := queries.CreateUser(ctx, in.Body.Email)
	if errors.Is(err, ErrDuplicateEmail) {
		return nil, httpx.Conflict("email is already registered")
	}
	if err != nil {
		// Logged via slog, masked as safe 500 JSON error
		return nil, err
	}
	return &CreateUserOutput{
		Status: http.StatusCreated,
		Body:   user,
	}, nil
}`;

export async function load() {
	return {
		heroCodeHtml: await renderCodeFrame(HERO_SNIPPET, 'go', 'internal/users/handler.go')
	};
}
