// Package weir lets a Go backend report usage, manage personal keys and
// charge for calls made through weir, the model gateway.
//
//   - Transport gives each call a trace of the app's own, never one that came
//     from a user, by which its cost is found. It goes under any HTTP client,
//     such as those of OpenAI's and Anthropic's SDKs.
//   - Client reads a trace's costs and the linked application's usage with
//     a ward machine token.
//   - EndUserClient reads usage by end user with the application's own key.
//   - MemberClient reads and edits a member's profile, manages their keys
//     and reads their usage and budgets with their credentials.
//
// The package weir/sdk/go/meter, a module of its own, makes a Client the meter
// of till/sdk/go/usage, which holds and takes customers' credit.
//
// The models are called with the vendors' own SDKs; there is no client for
// them here.
//
// The package is named weir and its path ends in sdk/go, so import it by name:
//
//	import weir "github.com/luminyra/weir/sdk/go"
package weir
