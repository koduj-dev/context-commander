import { NavLink, Outlet, Link } from "react-router-dom";
import { useEffect, useState } from "react";
import { LOCALES, LOCALE_NAMES, useI18n, useT } from "../i18n";
import { principalName } from "../lib/api";
import { useAuth } from "./auth";
import { useCrumbsValue, useDocumentTitle } from "./crumbs";
import { QuickFind } from "./QuickFind";
import { modifierLabel } from "../lib/platform";
import { Note, SelectField } from "../ui";
import { api } from "../lib/api";
import { useResource } from "../lib/resource";
import { initials } from "../lib/labels";
import { useTheme } from "./theme";

/**
 * The frame every screen sits in.
 *
 * The sidebar keeps its items visible at every width — below the narrow
 * breakpoint it becomes a horizontal strip rather than collapsing into a
 * menu. Hiding navigation behind a button would hide the one thing that must
 * stay obvious: which scope you are looking at.
 */

type IconProps = { d: string };
function Icon({ d }: IconProps) {
  return (
    <svg
      className="ico"
      viewBox="0 0 18 18"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={d} />
    </svg>
  );
}

const ICONS = {
  dashboard: "M3 9.5 9 4l6 5.5M4.5 8.5V15h9V8.5",
  projects: "M2 5.5h5l1.2 1.5H16V14H2zM2 5.5V3.5h4l1 1.5",
  organizations: "M3 15V4.5h5V15M11 15V7.5h4V15M2 15h14M5 7h1M5 9.5h1M13 10h1",
  registry: "M4 3.5h8l2 2.5v9H4zM6 7h6M6 9.5h6M6 12h4",
  administration:
    "M9 2.5 3.5 5v4.2c0 3 2.3 5.2 5.5 6.3 3.2-1.1 5.5-3.3 5.5-6.3V5z M6.8 9l1.6 1.6L11.6 7",
  agents: "M5 6.5h8v7H5zM9 3.5v3M7 9.5h.01M11 9.5h.01M7.5 11.5h3M3.5 9v2.5M14.5 9v2.5",
  tokens:
    "M11.5 3.5a3.5 3.5 0 1 0-3.3 4.6L4 12.3V15h2.7l.7-.7v-1.4h1.4l.9-.9v-1.4h1.4l.7-.7a3.5 3.5 0 0 0-.3-6.4M12 6h.01",
};

export function Shell() {
  const t = useT();
  const { locale, setLocale } = useI18n();
  const { theme, setTheme } = useTheme();
  const { me } = useAuth();
  const crumbs = useCrumbsValue();
  useDocumentTitle(t("app.name"));
  const [finding, setFinding] = useState(false);

  // ⌘K / Ctrl-K, the shortcut every console of this shape uses. Bound on the
  // document rather than on a field, because the point is to reach it from
  // anywhere without tabbing to the search box first.
  useEffect(() => {
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setFinding(true);
      }
    }
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  return (
    <div className="app">
      <a className="skip" href="#main">
        {t("app.skipToContent")}
      </a>
      <aside className="sidebar">
        <div className="brand">
          <Link to="/">
            <img
              className="logo-dark"
              src="/brand/cc-logo-horizontal-on-dark.svg"
              alt={t("app.name")}
              hidden={theme === "light"}
            />
            <img
              className="logo-light"
              src="/brand/cc-logo-horizontal-on-light.svg"
              alt={t("app.name")}
              hidden={theme !== "light"}
            />
          </Link>
        </div>

        <nav className="nav" aria-label={t("nav.workspace")}>
          <div className="nav-label">{t("nav.workspace")}</div>
          <NavLink to="/" end className={({ isActive }) => (isActive ? "active" : "")}>
            <Icon d={ICONS.dashboard} />
            <span>{t("nav.dashboard")}</span>
          </NavLink>
          <NavLink to="/projects" className={({ isActive }) => (isActive ? "active" : "")}>
            <Icon d={ICONS.projects} />
            <span>{t("nav.projects")}</span>
          </NavLink>
          <NavLink to="/organizations" className={({ isActive }) => (isActive ? "active" : "")}>
            <Icon d={ICONS.organizations} />
            <span>{t("nav.organizations")}</span>
          </NavLink>
          <NavLink to="/registry" className={({ isActive }) => (isActive ? "active" : "")}>
            <Icon d={ICONS.registry} />
            <span>{t("nav.registry")}</span>
          </NavLink>
          <NavLink to="/agents" className={({ isActive }) => (isActive ? "active" : "")}>
            <Icon d={ICONS.agents} />
            <span>{t("agents.title")}</span>
          </NavLink>
          <NavLink to="/tokens" className={({ isActive }) => (isActive ? "active" : "")}>
            <Icon d={ICONS.tokens} />
            <span>{t("tokens.title")}</span>
          </NavLink>

          {me?.is_installation_admin && (
            <>
              <div className="nav-label">{t("nav.installation")}</div>
              <NavLink
                to="/administration"
                className={({ isActive }) => (isActive ? "active" : "")}
              >
                <Icon d={ICONS.administration} />
                <span>{t("nav.administration")}</span>
              </NavLink>
            </>
          )}
        </nav>

        <Link className="sidebar-foot" to="/preferences" title={t("nav.preferences")}>
          <div className="avatar" aria-hidden="true">
            {initials(principalName(me) || "?")}
          </div>
          <div className="who">
            <b>{principalName(me)}</b>
            <span>{me?.email}</span>
          </div>
        </Link>
      </aside>

      <div className="main">
        <div className="topbar">
          <div className="crumbs">
            {crumbs?.path.map((part, i) => (
              <span key={i}>
                {part}
                <span className="sep">/</span>
              </span>
            ))}
            {crumbs && <b>{crumbs.current}</b>}
          </div>
          <div className="spacer" />
          <button className="search" type="button" onClick={() => setFinding(true)}>
            <svg
              className="ico"
              viewBox="0 0 18 18"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.4"
              aria-hidden="true"
            >
              <circle cx="8" cy="8" r="5" />
              <path d="m12 12 3 3" />
            </svg>
            <span>{t("find.open")}</span>
            <kbd>{modifierLabel("K")}</kbd>
          </button>
          {/* The kit's own control, so the language list looks like the rest
              of the product rather than like the operating system — and so
              every screen with a select gained the same thing at once. Driven
              by LOCALES, never by a list written out here: the hardcoded one
              kept showing three languages after six existed, which is a bug
              no type checker can see. Each language is named in itself, since
              someone who cannot read the current interface cannot find their
              own language in a list written in it. */}
          <span className="lang">
            <SelectField
              label={t("prefs.language")}
              value={locale}
              onChange={setLocale}
              options={LOCALES.map((l) => ({ value: l, label: LOCALE_NAMES[l] }))}
            />
          </span>
          <span className="seg" role="group" aria-label={t("theme.label")}>
            <button type="button" aria-pressed={theme === "dark"} onClick={() => setTheme("dark")}>
              {t("theme.dark")}
            </button>
            <button
              type="button"
              aria-pressed={theme === "light"}
              onClick={() => setTheme("light")}
            >
              {t("theme.light")}
            </button>
          </span>
        </div>
        <main className="page" id="main" tabIndex={-1}>
          {me?.is_installation_admin && <UpdateNotice />}
          {me?.signed_in_with === "token" && (
            <div className="mb">
              <Note tone="warn">{t("auth.tokenSessionNote")}</Note>
            </div>
          )}
          <Outlet />
        </main>

        {finding && <QuickFind onClose={() => setFinding(false)} />}
      </div>
    </div>
  );
}

/**
 * A newer release exists (docs/adr/0043). Only for administrators, who are
 * the ones who can upgrade, and only when the operator turned the check on;
 * otherwise the server knows nothing to say and this draws nothing.
 */
function UpdateNotice() {
  const t = useT();
  const version = useResource(() => api.installationVersion(), []);
  const v = version.data;
  if (!v?.update_available || !v.latest) return null;
  return (
    <div className="mb">
      <Note tone="info">
        {t("update.available", { latest: v.latest, current: v.current })}{" "}
        {v.url && (
          <a href={v.url} target="_blank" rel="noreferrer">
            {t("update.notes")}
          </a>
        )}
      </Note>
    </div>
  );
}
