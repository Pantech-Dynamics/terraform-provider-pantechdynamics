package alertrule

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Limits the API checks on a rule. Checking them here turns a 422 after
// apply into a plan-time error.
const (
	minCooldownMinutes = 5
	maxCooldownMinutes = 7 * 24 * 60
	maxEmailRecipients = 20
	maxRecipientLength = 64
)

// namePattern is the shape of a type name and of a parameter name. The list
// of types is not fixed here: a new type needs no provider release, and the
// API names an unknown one (UNKNOWN_ALERT_TYPE) on the type attribute.
var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// typeName checks that type looks like a type name, such as vm_burst.
type typeName struct{}

func (typeName) Description(context.Context) string {
	return "must be an alert type such as vm_burst: lower-case letters, digits and underscores"
}

func (v typeName) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (typeName) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !namePattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid alert type",
			fmt.Sprintf("%q is not an alert type. Use one such as %s.", req.ConfigValue.ValueString(), strings.Join(knownTypes, ", ")))
	}
}

// parameterMap checks parameter names and that no value is negative; the
// API checks each parameter's own range.
type parameterMap struct{}

func (parameterMap) Description(context.Context) string {
	return "parameter names are lower-case letters, digits and underscores, and values are whole numbers of at least 0"
}

func (v parameterMap) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (parameterMap) ValidateMap(ctx context.Context, req validator.MapRequest, resp *validator.MapResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for k, v := range req.ConfigValue.Elements() {
		p := req.Path.AtMapKey(k)
		if !namePattern.MatchString(k) {
			resp.Diagnostics.AddAttributeError(p, "Invalid alert parameter", fmt.Sprintf("%q is not a parameter name: use lower-case letters, digits and underscores, such as window_minutes.", k))
			continue
		}
		n, ok := v.(types.Int64)
		if ok && !n.IsNull() && !n.IsUnknown() && n.ValueInt64() < 0 {
			resp.Diagnostics.AddAttributeError(p, "Invalid alert parameter", fmt.Sprintf("%s is %d; parameters are never negative.", k, n.ValueInt64()))
		}
	}
}

// recipients checks email_recipients: member user ids, at most 20.
type recipients struct{}

func (recipients) Description(context.Context) string {
	return fmt.Sprintf("must be at most %d member user ids (usr_...)", maxEmailRecipients)
}

func (v recipients) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (recipients) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	elems := req.ConfigValue.Elements()
	if len(elems) > maxEmailRecipients {
		resp.Diagnostics.AddAttributeError(req.Path, "Too many email recipients", fmt.Sprintf("Got %d; a rule emails at most %d members.", len(elems), maxEmailRecipients))
	}
	for _, e := range elems {
		s, ok := e.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		id := s.ValueString()
		if !strings.HasPrefix(id, "usr_") || len(id) > maxRecipientLength || strings.ContainsAny(id, " \t\r\n") {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid email recipient",
				fmt.Sprintf("%q is not a member user id. Recipients are user ids of active members, starting with usr_.", id))
		}
	}
}

// atLeastOneChannel refuses channels with email, inbox and webhook all off:
// such a rule would tell nobody.
type atLeastOneChannel struct{}

func (atLeastOneChannel) Description(context.Context) string {
	return "at least one of email, inbox and webhook must be true"
}

func (v atLeastOneChannel) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (atLeastOneChannel) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	attrs := req.ConfigValue.Attributes()
	anyOn, anyUnknown := false, false
	for _, name := range []string{"email", "inbox", "webhook"} {
		b, ok := attrs[name].(types.Bool)
		if !ok {
			continue
		}
		if b.IsUnknown() {
			anyUnknown = true
		}
		if b.ValueBool() {
			anyOn = true
		}
	}
	if !anyOn && !anyUnknown {
		resp.Diagnostics.AddAttributeError(req.Path, "No alert channel",
			"Turn on at least one of email, inbox and webhook, or leave channels out to email and notify the owners and admins.")
	}
}
