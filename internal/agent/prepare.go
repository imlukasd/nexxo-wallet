// nexxo-fp: caed02a5
package agent

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"nexxo.local/wallet/internal/edge"
)

const (
	// Every name tells whether somebody has it. The limit covers both tools that
	// take names. One on calls would allow 20 names for each of 60 calls.
	namesPerMinute = 60
	maxMatches     = 10
	maxLines       = 20
	maxAmount      = 1_000_000

	// cardURI and cardType follow MCP Apps, which hosts use to show a page of ours.
	cardURI       = "ui://nexxo-wallet/prepared-transfer.html"
	cardType      = "text/html;profile=mcp-app"
	cardExtension = "io.modelcontextprotocol/ui"
)

// The card is the same for everybody. The host hands it the result of a call.
//
//go:embed card.html
var card string

type recipientInput struct {
	Query string `json:"query" jsonschema:"a handle, or part of the handle of somebody the user has paid before"`
}

type match struct {
	Handle     string `json:"handle"`
	PaidBefore bool   `json:"paidBefore"`
}

type recipientOutput struct {
	Matches  []match `json:"matches"`
	Complete bool    `json:"complete" jsonschema:"false if more people match. Ask for a longer part of the name"`
}

type lineInput struct {
	To     string `json:"to" jsonschema:"exact handle, 3 to 20 characters of a-z, 0-9 and _"`
	Amount int64  `json:"amount" jsonschema:"whole VND from 10000 to 1000000, so 100k is 100000"`
}

type prepareInput struct {
	Lines []lineInput `json:"lines" jsonschema:"1 to 20 different people, together at most 1000000 VND"`
}

type preparedLine struct {
	To     string `json:"to"`
	Amount string `json:"amount"`
}

type prepareOutput struct {
	IntentID  string         `json:"intentId"`
	Lines     []preparedLine `json:"lines"`
	Total     string         `json:"total"`
	Currency  string         `json:"currency"`
	ExpiresAt string         `json:"expiresAt"`
	ReviewURL string         `json:"reviewUrl" jsonschema:"where the user checks and confirms it"`
	Note      string         `json:"note"`
}

type statusInput struct {
	IntentID string `json:"intentId" jsonschema:"the value intentId of prepare_transfer"`
}

type statusOutput struct {
	IntentID       string   `json:"intentId"`
	State          string   `json:"state" jsonschema:"awaiting, posted, refused, dismissed or expired. Money has moved only if it is posted"`
	Reason         *string  `json:"reason" jsonschema:"why the wallet refused the payment"`
	TransactionIDs []string `json:"transactionIds"`
	ExpiresAt      string   `json:"expiresAt"`
}

const awaitingNote = "No money has moved. The user has to open reviewUrl, check every line and confirm with the PIN."

func (s *service) addTransferTools(server *mcp.Server, read func(name, title, description string) *mcp.Tool) {
	no := false
	mcp.AddTool(server, read("find_recipient", "Find a recipient",
		"Finds the handle of the person the user means. Part of a name finds only people the user has paid. If several match, ask the user which one."), s.find)
	mcp.AddTool(server, &mcp.Tool{Name: "prepare_transfer",
		Description: "Stores a transfer for the user to check and confirm in the wallet. It moves no money. The same call again returns the same waiting transfer.",
		Annotations: &mcp.ToolAnnotations{Title: "Prepare a transfer", DestructiveHint: &no, IdempotentHint: true, OpenWorldHint: &no},
		Meta:        mcp.Meta{"ui": map[string]any{"resourceUri": cardURI}}}, s.prepare)
	mcp.AddTool(server, read("get_transfer_status", "Status of a prepared transfer",
		"What the wallet has recorded about a prepared transfer."), s.status)
	server.AddResource(&mcp.Resource{URI: cardURI, Name: "prepared-transfer", Title: "Prepared transfer", MIMEType: cardType},
		func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: cardURI, MIMEType: cardType, Text: card}}}, nil
		})
}

// earlier belongs to every refusal that a repeated call can meet although the
// first one was stored and only its answer was lost.
const earlier = " This call stored nothing. If the answer to an earlier call was lost, that earlier call may still wait in the wallet."

// spendNames takes n names from the minute of this user, before anybody is looked up.
func (s *service) spendNames(ctx context.Context, n int, note string) error {
	if wait := s.names(from(ctx).userID, n); wait > 0 {
		return &problem{"rate_limited", fmt.Sprintf("Too many names in a short time. Try again in %d seconds.%s", wait, note)}
	}
	return nil
}

func (s *service) find(ctx context.Context, _ *mcp.CallToolRequest, in recipientInput) (*mcp.CallToolResult, recipientOutput, error) {
	out := recipientOutput{Matches: []match{}}
	query := strings.ToLower(strings.TrimSpace(in.Query))
	if !queryPattern.MatchString(query) {
		return nil, out, invalid("query is a handle or a part of it: up to 20 characters of a-z, 0-9 and _, without accents or spaces.")
	}
	if err := s.spendNames(ctx, 1, ""); err != nil {
		return nil, out, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	rows, _ := s.pool.Query(ctx, "SELECT handle, paid_before FROM app.agent_recipients($1, $2)", from(ctx).digest, query)
	matches, err := pgx.CollectRows(rows, pgx.RowToStructByPos[match])
	if err != nil {
		return nil, out, failed(err, tryAgain)
	}
	out.Complete = len(matches) <= maxMatches
	if !out.Complete {
		matches = matches[:maxMatches]
	}
	// The whole name comes first, so that the limit never hides it. If it belongs
	// to a stranger, the people this user has paid go before it.
	if len(matches) > 1 && !matches[0].PaidBefore {
		matches = append(matches[1:], matches[0])
	}
	out.Matches = append(out.Matches, matches...)
	return nil, out, nil
}

// checkLines explains what the database would refuse without a reason.
func checkLines(lines []lineInput) (targets []string, amounts []int64, total int64, err error) {
	if len(lines) == 0 || len(lines) > maxLines {
		return nil, nil, 0, invalid("Nothing was prepared: lines holds 1 to 20 people.")
	}
	seen := map[string]bool{}
	for _, l := range lines {
		switch {
		case !handlePattern.MatchString(l.To):
			return nil, nil, 0, invalid("Nothing was prepared: to is an exact handle, 3 to 20 characters of a-z, 0-9 and _. Use find_recipient.")
		case l.Amount < edge.MinTransferVND || l.Amount > maxAmount:
			return nil, nil, 0, invalid("Nothing was prepared: amount is whole VND from 10000 to 1000000 for each person.")
		case seen[l.To]:
			return nil, nil, 0, invalid("Nothing was prepared: " + l.To + " is there twice. Use one line for each person.")
		}
		seen[l.To] = true
		total += l.Amount
		targets, amounts = append(targets, l.To), append(amounts, l.Amount)
	}
	if total > maxAmount {
		return nil, nil, 0, invalid("Nothing was prepared: the lines add up to more than 1000000 VND.")
	}
	return targets, amounts, total, nil
}

func (s *service) prepare(ctx context.Context, _ *mcp.CallToolRequest, in prepareInput) (*mcp.CallToolResult, prepareOutput, error) {
	var out prepareOutput
	targets, amounts, total, err := checkLines(in.Lines)
	if err != nil {
		return nil, out, err
	}
	if err := s.spendNames(ctx, len(targets), earlier); err != nil {
		return nil, out, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var result string
	var id, target *string
	var expires *time.Time
	// One statement is one transaction. The intent is stored once it has answered.
	err = s.pool.QueryRow(ctx, "SELECT outcome, intent_id::text, expires_at, target FROM app.agent_prepare($1, $2, $3)",
		from(ctx).digest, targets, amounts).Scan(&result, &id, &expires, &target)
	if err != nil {
		return nil, out, notPrepared(err)
	}
	switch {
	case (result == "created" || result == "open") && id != nil && expires != nil:
	case result == "recipient_not_found" && target != nil:
		return nil, out, &problem{result, "Nothing was prepared: nobody has the handle " + *target + ". Use find_recipient or ask the user."}
	case result == "self_transfer" && target != nil:
		return nil, out, &problem{result, "Nothing was prepared: " + *target + " is the user. Nobody can pay themselves."}
	case result == "too_many_open":
		return nil, out, &problem{result, "Nothing was prepared: five transfers already wait in the wallet. The user has to confirm or decline one first."}
	default:
		return nil, out, &problem{"integrity_error", "The wallet is not available right now. Try again later."}
	}
	out = prepareOutput{IntentID: *id, Total: strconv.FormatInt(total, 10), Currency: currency,
		ExpiresAt: expires.UTC().Format(time.RFC3339), ReviewURL: s.origin + "/#intent=" + *id, Note: awaitingNote}
	for i, to := range targets {
		out.Lines = append(out.Lines, preparedLine{to, strconv.FormatInt(amounts[i], 10)})
	}
	return nil, out, nil
}

// notPrepared says "nothing was prepared" only when the database said so itself.
// Otherwise the intent can be there, and the same call finds it.
func notPrepared(err error) error {
	var rejected *pgconn.PgError
	if errors.As(err, &rejected) {
		switch rejected.Code {
		case "WS001":
			return &problem{"transfers_paused", "Transfers are paused in the wallet. Try again later." + earlier}
		case "22023":
			return invalid("Nothing was prepared: the wallet does not accept these lines.")
		}
		// Class 57 is a statement or a server that was stopped.
		if !strings.HasPrefix(rejected.Code, "57") {
			return failed(err, "")
		}
	}
	if errors.Is(err, ErrUnsafe) {
		return failed(err, "")
	}
	return &problem{outcome(err), "The wallet did not answer. The transfer may have been stored, but no money has moved. " +
		"Call prepare_transfer again with the same lines in the same order: a stored transfer is returned and not prepared twice."}
}

func (s *service) status(ctx context.Context, _ *mcp.CallToolRequest, in statusInput) (*mcp.CallToolResult, statusOutput, error) {
	out := statusOutput{IntentID: in.IntentID}
	if !idPattern.MatchString(in.IntentID) {
		return nil, out, invalid("intentId is the value that prepare_transfer returned.")
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var expires time.Time
	err := s.pool.QueryRow(ctx, "SELECT state, reason, transaction_ids::text[], expires_at FROM app.agent_intent($1, $2)",
		from(ctx).digest, in.IntentID).Scan(&out.State, &out.Reason, &out.TransactionIDs, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, out, &problem{"not_found", "This wallet has no prepared transfer with this intentId."}
	}
	if err != nil {
		return nil, out, failed(err, tryAgain)
	}
	out.ExpiresAt = expires.UTC().Format(time.RFC3339)
	return nil, out, nil
}
