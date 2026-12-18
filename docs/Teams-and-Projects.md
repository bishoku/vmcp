# Teams, projects and upstream tool approval

[Ownership](#ownership) · [Example](#example) · [Approvals](#tool-approvals) · [GitOps](#api-and-gitops) · [Bulk access](#bulk-tool-access-workflow)

Teams represent externally managed IdP groups. vMCP has no local user/password or
membership editor. Platform admins and holders of tenant `teams.manage` can create teams
and update their exact OIDC issuer and group claim value. Review this grant
carefully because it can affect membership and sign-in.
Use stable group IDs when available; email group names are accepted when that is
what the trusted provider emits. User email is not evidence of group membership.
The existing `VMCP_OIDC_GROUPS_CLAIM` setting selects the claim (including dotted
paths). Missing claims never create teams or grant default editor access.

## Ownership

- An upstream has one owner team, or an empty `ownerTeam` for Default/unmanaged.
- A project has one owner team, or Default/unmanaged ownership.
- A virtual server has one `project` (default `default`) and inherits its owner.
- A project can contain multiple virtual servers. Upstreams are independent of projects.
- Platform admins manage independent claim mappings and role assignments. Project management and ownership transfers have their own permission checks.
- Explicit team-scoped role assignments authorize management of connections, virtual servers and credentials. Group membership alone is not an authorization grant.
  A credential spanning another team's virtual server cannot be managed by them.
- Viewer/editor labels do not grant unmanaged-resource access. Assign tenant or unmanaged permissions explicitly. Platform admins have explicit full management authority.
- Team-only users can create owned upstreams and virtual servers in their projects;
  they cannot create unmanaged resources. API checks enforce this independently of UI.

The built-in Default
project cannot be assigned to a team.

For [Composite REST](Composite-REST.md#when-an-operation-is-missing), distinguish
the package visibility, the composite owner and the virtual server's project.
A tenant-visible package does not expand a team's provider access. Binding a
provider does not publish its underlying operation as a standalone tool.

## Delete a team or project

In **Teams & projects**, open the record, select **Delete team** or **Delete project**
and confirm the name and identifier. Deletion is permanent. Existing holders of
tenant `teams.manage` can delete teams. Holders of `projects.manage` can delete
projects within their scope. The built-in Default project is protected.

- Before deleting a team, move or remove its projects, upstreams (including
  composite upstreams) and team-scoped plugin versions.
- Before deleting a project, move or remove all its virtual servers.
- Remove or reassign direct role assignments for either record. Disabled records
  and assignments also block deletion. Ask a platform administrator for help if
  you cannot see or change a dependency.

Deleting a team removes the local group association. External identity groups,
independent claim mappings and historical audit data remain intact.
Reusing an identifier creates a new identity.

For API clients, get the item's `etag` from `GET /api/v1/teams` or
`GET /api/v1/projects`. Send the value in double quotes in the `If-Match` header
on `DELETE /api/v1/teams/{slug}` or `DELETE /api/v1/projects/{slug}`.
A successful deletion returns 204. Resolve dependencies on 409. On 412, fetch
the list again and review the current record before retrying. Missing tags and
wildcards return 428. Include the listed `etag` and `version` in POST edits
to detect replacement as well as updates. Exports omit the tag.
Apply still reconciles by slug and can recreate explicitly declared records.
Pruning does not delete teams or projects.

## Example

In **Teams & projects**, a platform admin registers `crm` with issuer
`https://idp.example` and group `crm-product-owners`, and `channels` with group
`chat-product-owners`. They create project `customer-chat` owned by `channels`.
The CRM upstream belongs to `crm`. A member of `channels` creates a virtual server
under `customer-chat`, selects `crm/get_customer`, and requests access from the
same management page. A CRM owner approves the request. Selecting a tool alone
does not authorize it. The tool must also pass the existing virtual-server policy
and caller authentication/quota checks.

Team membership comes from verified OIDC sign-in claims. Team claims expire after
15 minutes and require a fresh sign-in to renew. Existing global session roles
keep their original lifetime; expired team claims no longer add scoped rights.
An IdP must emit current claims on that fresh authentication. This is bounded
claim freshness, not instant LDAP change notification or SCIM synchronization.
Changing a team mapping is checked from PostgreSQL on subsequent API requests.
Sign in again when a new mapping needs claims absent from the current session.
Audit identifies people by issuer/subject; durable permissions belong to resources.

## Tool approvals

A grant identifies `(virtualServer, upstream, tool)` and has `pending`, `approved`,
`rejected` or `revoked` status. Requests are made by the virtual-server owner;
decisions are made by the upstream owner (or platform admin). Updates use the
record's `version`; stale changes fail with 412. This is permission to expose a
tool, not a human approval on each invocation. It does not enforce backend row-level
access to customer data.

Unmanaged upstreams do not require grants. Same-team tools are implicitly allowed
when no grant exists. The first same-team request is automatically approved.
After rejection or revocation, a renewed request stays pending across retries.
Only an explicit approval restores publication. Use revoke to withdraw an approval.
A managed upstream still requires approval when consumed from Default. A decision
for one virtual server grants nothing to other servers, even in the same project.

The data plane filters tools when publishing its immutable configuration snapshot.
No ownership database lookup is added to each tool call. Existing snapshot freshness
and pre-dispatch reauthorization rules apply; revocation is not instantaneous and
cannot undo an external side effect already dispatched. It affects listing and calls
on existing sessions as snapshots converge.

Ownership transfers revoke explicit grants involving the changed source or consumer.
Previously implicit same-team access is recalculated from the new ownership. Review
and reapprove required connections after transfer. Returning an upstream to unmanaged
removes the approval requirement and is therefore platform-admin-only.

This release's approval workflow covers tools. Cross-team resources, prompts,
subscriptions and upstream instructions are not implicitly shared: they require an
unmanaged upstream or the same owner team. No semantic search or dynamic registry
is introduced. The shared tool picker exposes tool metadata, not connection secrets.

## API and GitOps

- `GET/POST /api/v1/teams`: list teams; platform-admin create/update.
- `GET/POST /api/v1/projects`: list visible projects; platform-admin create/update.
- `GET/POST /api/v1/tool-grants`: list visible requests; request/decide with `version`.
- `GET /api/v1/tool-catalog`: paged shared tool metadata for explicit selection.
- Upstream writes accept `ownerTeam`; an empty string selects unmanaged ownership.
- Virtual-server writes accept `project`; `default` selects the legacy workspace.
- Omitted ownership fields preserve existing assignments on update.

Tenant-wide export/apply requires platform admin once teams exist. With no teams,
legacy GitOps role behavior remains unchanged. Export includes teams, projects,
resource assignments and explicit grants. Apply reconciles these atomically;
omitting governance arrays preserves them. `prune` continues to manage upstreams,
virtual servers and bindings, not teams/projects/grants separately. There is no
project-scoped GitOps endpoint in this release. Use scoped resource APIs for team
changes. Exported identity mappings are configuration metadata; restrict their access.

Team/project records can be updated; deletion/archival UI is not included in this
first release. Neither a user directory nor IdP group enumeration is required.

## Bulk tool access workflow

Adding tools to a virtual server saves selections; it does not submit approval
requests. In the server's Tools editor, the approval summary distinguishes
**Request not submitted**, **Pending owner approval**, **Approved**, and
**Approval not required**. It counts approval-cleared selections, not the live
agent catalog: policy and upstream availability still apply.

For a saved server, choose **Request all missing approvals**, or select tools and
choose **Request access for selected**. Unsaved drafts must be saved first.
For more than 200 missing approvals, the action requests the next 200; refresh
and repeat for the remaining tools. Rejected/revoked tools are never silently included in the all-missing action;
explicitly select them to request again. Review the server/upstream groups and
supply a shared reason before submitting. Existing approvals remain unchanged.

Open **Access → Tool access** for all visible requests. The old ownership link
redirects here. **Needs my review** shows pending requests you can approve or
reject. **My servers’ requests** uses your virtual server read scope. Search by
tool, upstream, virtual server, team, project or reason. Results use 50 rows per
page. Selection applies to the current page and each action shows its eligible count.

For one provider, open **Upstreams → Tool access** on its detail page or follow
the pending count on its card. The upstream list can filter for pending requests.
Counts include only visible requests. Approvers without upstream read permission
can work in the central queue without loading configuration inventories.

On a virtual server, **Capabilities** shows approval status and request actions
for saved tools when authorized. The editor also retains its request workflow.
Review shows the saved reason and last actor. A later decision replaces these
fields. Administrators can consult Management History for earlier changes.

Rejection requires a pending request and revocation withdraws an approval.
Both require a nonblank reason for single and bulk writes. Direct provider
approval remains available. The server checks permission and version on every write.

`GET /api/v1/tool-grants` accepts `upstream`, `server`, `q`, `status` and
`queue=review|outgoing`. Pass `limit` or `offset` for a page with a filtered
total, counts before the status filter and decision permissions by upstream.
Omitting both preserves the original list response. Use `summary=pending` for
counts grouped by visible upstream.

`POST /api/v1/tool-grants/bulk` accepts an `items` array of 1–200 grant objects.
Each item uses its current `version` (0 for a new request), passes the existing
ownership checks, and commits independently with a per-tool mutation audit.
The response reports `changed`, `unchanged`, `failed`, and an outcome/error code
for each identity. Duplicate identities invalidate the batch before any writes.
Refresh after conflicts or an interrupted response; never replay an entire batch
blindly. Successful approval means the control-plane saved the decision, not
that every data-plane instance has already published it.

## Composing tools in the virtual server editor

The Tool picker combines **Available** and **Shared** tabs. Available lists stored
catalogs of upstreams you can manage; Shared exposes metadata from other teams,
without connection details. Both tabs start without an upstream selection. Choose
an upstream, or search across the current tab without choosing one. **All
upstreams** starts with collapsed groups, with ten upstream groups shown at a time.

Each group can be collapsed and shows its tool/selection counts. Open a group to
browse 25 tools at a time, add an individual tool, or add all remaining tools from
that group. While searching, the bulk action adds only matching tools, including
matches beyond the currently displayed page. Existing selections are not added
again. These actions edit the draft only; saving and approval submission remain
separate.

On desktop the bounded picker sits next to the wider Exposed tools panel. On
smaller screens it starts collapsed under **Add tools**. Expanding catalogs does
not make the picker grow without limit; its results scroll independently.
