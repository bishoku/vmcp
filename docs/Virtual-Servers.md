# Virtual servers

[Naming](#naming) · [Composition](#ordering-and-the-ui) · [Missing tools](#orphans-and-disabled-upstreams) · [Example](#example) · [Guidance](#agent-guidance)

A **virtual server** is an endpoint, `/mcp/v1/virtual/{slug}`, that exposes curated upstream tools, resources, URI templates and prompts. Agents
connect to it like to any MCP server.

| Field | Meaning |
|---|---|
| `slug`, `name`, `description` | Identification |
| `enabled` | Disabled servers are not served |
| `authRequired` | Default `true`. Callers need a permitted [agent key](Agent-Keys-and-Authentication.md) or a valid token matching an authorized [OAuth binding](OAuth-for-Agents.md) |
| `upstreamMetadata` | [Readable values by REST upstream](#upstream-metadata) |
| `tools` | Ordered selections: `{upstream, tool, alias?, description?}` |
| `catalog` | Resource/template/prompt selections: `{upstream, kind, name, alias?, description?}`; [routing rules](MCP_CATALOGS.md) |
| `clientFeatures` | Opt-in sampling, roots and form elicitation permissions; [limits and host consent](MCP_CLIENT_FEATURES.md) |
| `policy` | [Tool policy](Tool-Policies.md) |
| `pii` | [PII masking](PII-Masking.md) |
| `rateLimitPerMinute` | [Rate limit](Rate-Limits.md) |

## Upstream metadata

Two virtual servers can call one REST operation with different headers. In the
server editor, select the tools and open **Upstream metadata**. Required fields appear
automatically. Use **Add** for optional fields. Shared tools work with catalog access alone.
REST and mock REST tools use their upstream slug. Composite tools use the REST dependencies
of the selected operation. Tools sharing a target use the same values.
You can enter fields manually before a mapping exists or when discovery fails.
**Upstream metadata** and **Agent preview** show pending or failed lookups. Use **Retry**
to check the same selection again without losing manual entries. When a selected composite
may still use an unmapped target, the editor keeps its manual values. If metadata is unchanged, the server
removes values for unused targets when saving. If you edited metadata, remove any unused
targets before saving.
Untouched placeholders are omitted from disabled drafts. The editor asks for confirmation
before removing values when the last tool using a discovered target is removed.

**Anyone who can read the virtual server or its configuration export can read
these values.** They are stored as plain configuration. Only enter tokens if
everyone with that access is allowed to copy and use them. Check who controls
the upstream endpoint, mappings and published operations before sharing a value.

For example, save this on one server and use `SUPPORT` on another.

```json
{"upstreamMetadata":{"orders":{"channelCode":"MOBILE"}}}
```

Configure Caller context once on the `orders` upstream.

```json
{
  "callerContext": {
    "enabled": true,
    "namespaces": [{
      "metaKey": "vmcp/internal",
      "fields": [{"name": "channelCode", "header": "X-Channel-Code", "required": true}]
    }]
  }
}
```

Every orders operation now receives the server's channel. Other upstreams never
inherit it. Clients cannot override it using `_meta`. Unmapped values stay
inactive until a matching rule is enabled. For Authorization, supply the raw
token with Bearer enabled or the entire header value with Bearer disabled.

- Configure required values on all enabled servers before enabling a mapping.
  Alternatively, save the mapping as optional first. Required values are checked
  again at dispatch. Test with a tool call through the virtual server.
- PUT, PATCH and apply preserve omitted metadata on retained targets. Supplying
  the map replaces all values. Use `{}` to clear it. Removing the final tool
  using a target drops its binding. Reusing an upstream slug cannot recover it.
- Each target accepts up to 16 string fields, 8 KiB per value including any
  Bearer prefix and 32 KiB per encoded map. Field names use letters, digits,
  underscores or hyphens. The client metadata limit applies separately.

## Naming

An exposed tool is named `{upstream}__{tool}` unless you set an `alias`, which lets you resolve clashes (two upstreams
with an `echo` tool) or give agents friendlier names. Exposed names must be unique within a virtual server; the API and
UI report duplicates.

## Overriding descriptions

`description` replaces the upstream description **in `tools/list` of this virtual server only**. The same upstream tool
can be described differently elsewhere, which helps agents choose between look-alike tools.

- Empty or omitted: the upstream text is used.
- Reads return `upstreamDescription` (current upstream text) and `descriptionDrift`: `true` when the upstream text
  changed after the override was written. The UI shows the upstream text and a warning. Saving the selection again
  acknowledges the change (even a repeated apply of the same document does).
- At most 20,000 Unicode characters (also applies to resource, template and prompt description overrides). Only the description is overridden; input schemas are passed through unchanged.

## Ordering and the UI

In **Capability composition**, the tool picker searches managed and shared upstreams together.
Filter by source, team or upstream, then check or uncheck a tool to change the draft.
The counts show selected tools out of the matching tools in each group. Bulk additions include
matches beyond the visible page. **Naming options** controls prefixes for new selections.

In **Exposed tools**, use **Configure metadata** to jump to missing fields. Policy and upstream
approval appear separately. Save new tools to check their approval status. To remove a set,
filter the exposed tools and review the count before confirming removal across all matching pages.
Open a selection to change its alias, description or policy. Use the handle or
keyboard to reorder. In saved details, inspect the published selection without
entering edit mode.

For a large catalog, start with the saved selection and narrow it by upstream
or name. Check the exposed alias, description and policy before adding more
tools. Save, then compare `tools/list` with the intended client identity.
An editor's view can include tools the caller cannot use. Check
[orphaned selections](#orphans-and-disabled-upstreams) and
[publication readiness](composite-embedded.md#preparation-and-revocation)
before removing a missing tool.

The Virtual Servers page lists saved servers in a searchable table, with capability
counts, authentication, rate limits and status. Select a server to open its
read-only detail page. Overview, Capabilities, Guidance, Access, Protection, Connect and
Activity remain available without entering edit mode.

In **Capabilities**, choose **Details** on a tool to compare the exposed name
and description with the source, inspect input and output schemas or copy their
JSON. Previous and Next follow filtered tool order. Reading the server permits
reading schemas of its selected tools, even with pending approval or a deny
policy. This does not authorize invocation or reveal the full upstream catalog.
The read-only API is `GET /api/v1/virtual-servers/{slug}/tools/{tool}`, where
`tool` is the exposed name. Removed selections are unavailable. A selection that
lost its source tool is marked missing.

Editing from Capabilities, Guidance or Protection opens the matching section.
Other entry points start with Server identity. Save and Cancel return to the
originating tab when available.

Choose **Edit configuration** at the top to open the full-page editor at
`/virtual-servers/<slug>/edit`. Order of `tools` is the order agents see. In the
editor, drag tools to reorder, type aliases and descriptions, and set per-tool
policies. **Save** returns to the saved detail page; **Cancel** returns without
applying changes and prompts before discarding a dirty draft. Viewers cannot edit.
**New virtual server** opens a dedicated creation page. Existing `?inspect=<slug>`
links redirect to read-only details.

## Orphans and disabled upstreams

If an upstream tool disappears after a refresh the selection is reported as orphaned and is not served. Tools of a
disabled upstream are skipped.

## Example

```json
{
  "name": "Support agent",
  "authRequired": true,
  "tools": [
    {"upstream": "crm", "tool": "search_customers", "alias": "find_customer",
     "description": "Look up a customer by e-mail or phone. Read-only."},
    {"upstream": "tickets", "tool": "create_ticket"}
  ],
  "policy": {"default": "allow", "tools": {"create_ticket": "deny"}},
  "pii": {"enabled": true, "detectors": ["email", "phone"]},
  "rateLimitPerMinute": 120
}
```

### Editing long descriptions

Selected capabilities show a compact description summary. **Edit description** opens
an editor with the full plain text, the current upstream source, and an agent view
of the effective description and exposed name. Line breaks and spacing are preserved.
The agent view previews configuration before any configured PII masking.

**Apply to draft** updates the virtual server form only; use the existing server
save action to publish changes. Cancel leaves the form unchanged. **Use upstream
description** clears the override in the editor; apply and save to publish that
change. Upstream descriptions are read-only and are not limited by the override
editor's 20,000-character limit. The existing 1 MiB control-plane request budget
still applies to the complete server update. Capabilities on the detail page can be inspected
without entering edit mode.

On desktop screens (1,024 px and wider), **Compare** shows the current upstream
and the override draft side by side. Removed and added lines have both color and
minus/plus indicators; whitespace and line breaks are preserved. This compares
against the current source, not historical upstream revisions. An empty override
inherits the source and therefore has no effective differences. Very large changed
sections are grouped into removed/added blocks to keep comparison work bounded.
Comparison is unavailable on smaller screens; resizing to mobile switches to the
agent view without changing the draft.

## Agent guidance

The **Guidance** detail tab and the **Agent guidance** editor panel manage content
owned by a virtual server. This is additive: selected upstream resources, resource
templates, prompts, description overrides and tool routing continue to work as before.
Enabled local resources and prompts also appear in the Capabilities detail list.

- **Server instructions** are returned by legacy MCP initialization and modern `server/discover`. They
  provide a short introduction, not an enforced system prompt. Repeat the
  corresponding request to receive changed instructions.
- **Local resources** publish plain text or Markdown at
  `vmcp://guidance/resource/<name>`. Agents discover them with `resources/list`
  and read them with `resources/read`.
- **Local prompts** publish as `vmcp_local__<name>` through `prompts/list` and
  `prompts/get`. Each prompt contains ordered user/assistant text messages and
  optional or required string arguments. Optional omitted arguments become empty
  text. Unknown arguments and missing required arguments are rejected.

Each of the three content types works independently, even without tools or
upstream selections. Virtual servers no longer publish upstream initialization
instructions. Remove `guidance.upstreamInstructions` from old configurations
before applying them. Existing database keys are ignored. The former
`vmcp://guidance/upstream/<slug>` resources are unavailable.

Clients decide whether and when to consume resources and prompts. Guidance does
not execute tools, enforce a call order, fetch external content, or grant access.
Local resource templates, executable workflows, template expressions/conditionals,
argument completion and resource subscriptions are outside this first version.
Existing upstream template/completion/subscription support is unchanged.

### Editing and references

Long content uses compact summaries and a wide editor. **Apply to draft** changes
only the draft; the virtual server's main **Save** publishes all changes together.
Cancel/close asks before discarding edited content. Read-only detail views provide
content inspection and prompt preview with sample argument values. Preview performs
literal substitution only, before runtime policy/PII processing; it makes no MCP calls.

A new prompt starts with one user message. **Add conversation example**
inserts a user request and a sample assistant reply before your prompt.
You write both parts of the example. Use the arrows to reorder messages.
All messages travel together in one `prompts/get` response. End with a user
request when you want the model to respond.

**Agent preview** in Guidance shows configured instructions, tools, resources
and prompts together. It does not simulate a specific caller. **Duplicate**
creates a disabled copy of a prompt on the same virtual server. **Insert resource**
adds a local URI as plain text to instructions or a prompt. Renaming a resource
does not rewrite those URIs.

**Insert tool** creates or reuses a stable `{{tool:key}}` reference. Review
bindings under **Advanced**. **Insert argument** inserts a defined prompt input. The snapshot
resolves the current exposed name, including aliases. Prompt messages additionally
support `{{arg:name}}`. Substituted argument text is never evaluated as another
placeholder. Other text is preserved verbatim; there is no general template engine.

A referenced tool must remain selected when saving. If discovery, upstream disablement
or policy later makes it unavailable, dependent resources/prompts are omitted and
instructions with unavailable references are withheld. Independent local content
continues to work. Tool references are scoped to the current tenant.

### API and limits

The existing OpenAPI virtual-server POST, GET, PUT and PATCH operations accept a
`guidance` object. The individual GET returns full content; inventory lists omit
that payload and expose `hasGuidance`. Existing version/ETag concurrency checks,
admin authorization, change auditing and export/apply apply to guidance too.

Omitting `guidance` on PUT preserves saved content for older clients; supplying
`{}` clears it. PATCH replaces only supplied non-null guidance members; arrays
replace in full. For example, `{"guidance":{"instructions":"New introduction"}}`
keeps resources/prompts, while `{"guidance":{"resources":[]}}` clears only resources.
An omitted/null member is preserved on PATCH. Export/apply round-trips full guidance.

Limits use Unicode character counts: 4,000 for server instructions; 20,000 per
resource body or description; 20,000 combined message characters per prompt;
120 for titles; 1,000 for argument descriptions. Each virtual server allows up to
100 resources, 100 prompts and 100 tool references. Each
prompt allows up to 20 arguments and 20 messages. The guidance document must fit
in 512 KiB, within the existing 1 MiB complete API request budget. Rendered prompt
messages are bounded to 100,000 characters in total. Local identities are validated
for collisions with selected upstream identities; no implicit shadowing occurs.

Example `guidance` member for a server selecting `crm/search_customers`:

```json
{
  "instructions": "Read vmcp://guidance/resource/workflow before using {{tool:find}}.",
  "toolReferences": [{"key":"find","upstream":"crm","tool":"search_customers"}],
  "resources": [{
    "name":"workflow", "title":"Customer workflow", "description":"Safe lookup sequence",
    "enabled":true, "mimeType":"text/markdown",
    "text":"1. Call {{tool:find}}.\n2. Ask for clarification if multiple customers match."
  }],
  "prompts": [{
    "name":"customer-review", "title":"Review customer", "description":"Prepare a customer review",
    "enabled":true,
    "arguments":[{"name":"customer","description":"Customer to review","required":true}],
    "messages":[{"role":"user","text":"Review {{arg:customer}} using {{tool:find}} and follow the workflow resource."}]
  }]
}
```

Serving local content uses the immutable snapshot and prepared catalog indexes;
no content lookup is added to PostgreSQL on each read/render. Existing session
authorization/revocation, rate limiting, approval, PII masking and audit admission
and outcome handling remain on the request path. Disabling a virtual server or
revoking its credentials also protects local capabilities. For Composite REST, select the published plugin tool. Its provider operations
can stay private. See [binding and readiness](Composite-REST.md).

The editor groups agent guidance and access/protection settings into expandable
sections while keeping server identity and capability selection directly
accessible. Summary cards use the same layout as upstream and virtual-server
saved details. Expanding or collapsing a section does not discard draft changes;
validation links open the relevant section before focusing its field.
