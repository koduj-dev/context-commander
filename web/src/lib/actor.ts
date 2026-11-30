import type { useT } from "../i18n";

type Translate = ReturnType<typeof useT>;

/**
 * Who did something, as a reader should see it: the person, and the
 * personal agent that acted for them when one did — "Filip · claude-laptop"
 * (docs/adr/0044). One message key, so a language can order or punctuate
 * the pair its own way.
 */
export function actorName(t: Translate, person: string, agent?: string): string {
  return agent ? t("agents.actingFor", { person, via: agent }) : person;
}
