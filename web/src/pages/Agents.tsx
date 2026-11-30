import { useState } from "react";
import { useT } from "../i18n";
import { useCrumbs } from "../app/crumbs";
import { useFormat } from "../app/prefs";
import { api, type CreatedPersonalAgent } from "../lib/api";
import { useResource } from "../lib/resource";
import {
  Btn,
  Cell,
  Code,
  Copyable,
  DataTable,
  EmptyState,
  ErrorState,
  Loading,
  Mono,
  Note,
  PageHead,
  Panel,
  Row,
  SelectField,
  Stack,
  TextField,
} from "../ui";

const EXPIRY = {
  never: undefined,
  "90d": 90 * 86400,
  "1y": 365 * 86400,
} as const;

type ExpiryKey = keyof typeof EXPIRY;

/**
 * Personal agents (docs/adr/0044): named tokens that act as you, wherever
 * you have access. Created here because the server takes them only from a
 * browser session — an agent cannot mint another agent.
 */
export function Agents() {
  const t = useT();
  useCrumbs("agents", () => ({ path: [], current: t("agents.title") }));
  const f = useFormat();
  const { data, error, loading, reload } = useResource(() => api.personalAgents(), []);

  const [name, setName] = useState("");
  const [expiry, setExpiry] = useState<ExpiryKey>("1y");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<unknown>();
  const [created, setCreated] = useState<CreatedPersonalAgent>();

  const agents = data?.items ?? [];

  async function create() {
    if (!name.trim() || busy) return;
    setBusy(true);
    setFailure(undefined);
    try {
      setCreated(await api.createPersonalAgent(name.trim(), EXPIRY[expiry]));
      setName("");
      reload();
    } catch (err) {
      setFailure(err);
    } finally {
      setBusy(false);
    }
  }

  async function revoke(id: string, agentName: string) {
    if (!window.confirm(t("agents.confirmRevoke", { name: agentName }))) return;
    setFailure(undefined);
    try {
      await api.revokePersonalAgent(id);
      reload();
    } catch (err) {
      setFailure(err);
    }
  }

  return (
    <>
      <PageHead title={t("agents.title")} lead={t("agents.lead")} />

      <Stack>
        {created && <Connect agent={created} onClose={() => setCreated(undefined)} />}

        <Panel title={t("agents.title")} tight>
          {loading ? (
            <Loading />
          ) : error ? (
            <ErrorState error={error} onRetry={reload} />
          ) : agents.length === 0 ? (
            <EmptyState title={t("agents.empty")} body={t("agents.emptyBody")} />
          ) : (
            <DataTable
              columns={[
                { key: "name", label: t("agents.column.name") },
                { key: "created", label: t("tokens.column.created"), align: "r" },
                { key: "used", label: t("tokens.column.lastUsed"), align: "r" },
                { key: "expires", label: t("tokens.column.expires"), align: "r" },
                { key: "actions", align: "r" },
              ]}
            >
              {agents.map((a) => (
                <tr key={a.id}>
                  <td>
                    <Cell primary={<Mono>{a.name}</Mono>} />
                  </td>
                  <td className="r">
                    <span className="dim">{f.date(a.created_at)}</span>
                  </td>
                  <td className="r">
                    <span className="dim">
                      {a.last_used_at ? f.relative(a.last_used_at) : t("common.never")}
                    </span>
                  </td>
                  <td className="r">
                    <span className="dim">
                      {a.expires_at ? f.date(a.expires_at) : t("common.never")}
                    </span>
                  </td>
                  <td className="r">
                    <Btn kind="danger" small onClick={() => void revoke(a.id, a.name)}>
                      {t("tokens.revoke")}
                    </Btn>
                  </td>
                </tr>
              ))}
            </DataTable>
          )}
        </Panel>

        <Panel title={t("agents.create")}>
          <Row gap="sm">
            <TextField
              label={t("agents.name")}
              value={name}
              onChange={setName}
              placeholder={t("agents.namePlaceholder")}
              grow
            />
            <SelectField
              label={t("tokens.expiry")}
              value={expiry}
              onChange={setExpiry}
              options={[
                { value: "90d", label: t("tokens.expiry.90d") },
                { value: "1y", label: t("tokens.expiry.1y") },
                { value: "never", label: t("tokens.expiry.never") },
              ]}
            />
            <Btn kind="primary" onClick={() => void create()} disabled={busy || !name.trim()}>
              {busy ? t("common.loading") : t("agents.create")}
            </Btn>
          </Row>
          {failure !== undefined && (
            <div className="mt">
              <ErrorState error={failure} />
            </div>
          )}
        </Panel>
      </Stack>
    </>
  );
}

/**
 * What to paste where, with the token already in it. Shown once: only the
 * token's hash is stored.
 */
function Connect({ agent, onClose }: { agent: CreatedPersonalAgent; onClose: () => void }) {
  const t = useT();
  const mcp = `${window.location.origin}/mcp`;
  const claude = `claude mcp add --transport http context-commander ${mcp} --header "Authorization: Bearer ${agent.token}"`;
  const codex = `[mcp_servers.context_commander]\nurl = "${mcp}"\nbearer_token_env_var = "CC_TOKEN"`;
  const env = `export CC_TOKEN="${agent.token}"`;

  return (
    <Panel title={t("agents.created", { name: agent.name })}>
      <Note tone="warn">{t("agents.createdBody")}</Note>
      <div className="mt">
        <strong>{t("agents.claudeCode")}</strong>
        <Copyable value={claude}>
          <Code>{claude}</Code>
        </Copyable>
      </div>
      <div className="mt">
        <strong>{t("agents.codex")}</strong>
        <Copyable value={codex}>
          <Code>{codex}</Code>
        </Copyable>
        <Copyable value={env}>
          <Code>{env}</Code>
        </Copyable>
      </div>
      <div className="mt">
        <Btn onClick={onClose}>{t("common.close")}</Btn>
      </div>
    </Panel>
  );
}
