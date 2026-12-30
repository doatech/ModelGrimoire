package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
)

// Codes of a service's refusals that trying again won't change; each says
// what to do, and the gated, early-access, paid and site-only ones carry the
// page that does it (apperr.Error.Link).
const (
	CodeTokenRejected apperr.Code = "token_rejected" // the service doesn't take the token it was given
	CodeGated         apperr.Code = "gated"          // a Hugging Face model whose terms the token's account hasn't accepted
	CodeNoRepo        apperr.Code = "no_repo"        // no such repository, or a private one
	CodeEarlyAccess   apperr.Code = "early_access"
	CodePaid          apperr.Code = "paid"
	CodeNoQuant       apperr.Code = "no_quant"    // :QUANT names a quantisation the repo doesn't have
	CodeSiteOnly      apperr.Code = "site_only"   // a version its service offers only to use on its own site
	CodeNotAModel     apperr.Code = "not_a_model" // a direct link's file isn't one a scan lists
)

// Codes transfer uses too, so the queue reads one set.
const (
	CodeDenied  apperr.Code = "denied"
	CodeGone    apperr.Code = "gone"
	CodeWebPage apperr.Code = "web_page"
)

// maxJSON caps a service's JSON answer (docs/security.md, "The network").
const maxJSON = 8 << 20

// RequestError says what a request that got no answer means: the network
// gone, a redirect not followed, an address not allowed, or the request's
// own end.
func RequestError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		if errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			return apperr.Wrap(err, apperr.ServiceTimeout, "The server took too long to answer.")
		}
		return context.Cause(ctx)
	case errors.Is(err, httpx.ErrRedirect):
		return apperr.Wrap(err, apperr.ServiceError, "The link redirects too many times, or to an address that isn't https://, which Model Grimoire doesn't follow.")
	case errors.Is(err, httpx.ErrNotLocal):
		return apperr.Wrap(err, CodeDenied, "The link leads from your own network to a public address. Model Grimoire doesn't follow a link from your network out of it.")
	case errors.Is(err, httpx.ErrBlockedAddress):
		return apperr.Wrap(err, CodeDenied, "The link leads to a private network address. Model Grimoire connects to one only when the link itself points into your own network.")
	case httpx.Unreachable(err):
		return apperr.Wrap(err, apperr.Unreachable, "The server can't be reached. Check the link and your network connection.")
	}
	var apErr *apperr.Error
	if errors.As(err, &apErr) {
		return err // polite's busy, already a sentence
	}
	return apperr.Wrap(err, apperr.ServiceError, "The server's response couldn't be read.")
}

// ReadJSON decodes a service's JSON answer into v, reading at most 8 MiB.
func ReadJSON(resp *http.Response, v any) error {
	if err := json.NewDecoder(httpx.LimitReader(resp.Body, maxJSON)).Decode(v); err != nil {
		return apperr.Wrap(err, apperr.ServiceError, "The service's response couldn't be read.")
	}
	return nil
}

// Busy is a service's 429 or 503 that polite's pauses didn't get past, or
// another 5xx: something that passes by itself.
func Busy(service string, status int) error {
	return apperr.New(apperr.Busy, fmt.Sprintf("%s is busy or having problems (HTTP %d). Model Grimoire will try again later.", service, status))
}

// Close reads what is left of a small answer's body and closes it, so its
// connection can be reused.
func Close(resp *http.Response) {
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
}

// NextLink reads Link: <…>; rel="next", or "".
func NextLink(h http.Header) string {
	for _, v := range h.Values("Link") {
		for part := range strings.SplitSeq(v, ",") {
			target, params, ok := strings.Cut(part, ";")
			if !ok || !strings.Contains(strings.ReplaceAll(params, " ", ""), `rel="next"`) {
				continue
			}
			target = strings.TrimSpace(target)
			if strings.HasPrefix(target, "<") && strings.HasSuffix(target, ">") {
				return target[1 : len(target)-1]
			}
		}
	}
	return ""
}
