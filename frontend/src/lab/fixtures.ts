// Generated from ../../internal/strategies/strategies.json.
// Do not hand-edit: regenerate when the Flowseal catalog moves.

export interface StrategyFixture {
  id: string
  name: string
  profiles: number
}

/** Upstream release the catalog was taken from. */
export const STRATEGY_SOURCE = {
  "repo": "Flowseal/zapret-discord-youtube",
  "version": "2.0.0",
  "tag_commit": "7c8937de28e0cf6534e565f2ee3820450018e7f0",
  "published": "2026-12-03T11:34:31Z",
  "engine": "winws2 (zapret2)",
  "fetched": "2026-12-09",
}

/** The 24 built-in Flowseal strategies in catalog order. */
export const STRATEGIES: StrategyFixture[] = [
  { id: "alt", name: "ALT", profiles: 11 },
  { id: "alt10", name: "ALT10", profiles: 11 },
  { id: "alt11", name: "ALT11", profiles: 11 },
  { id: "alt12", name: "ALT12", profiles: 11 },
  { id: "alt13", name: "ALT13", profiles: 12 },
  { id: "alt14", name: "ALT14", profiles: 11 },
  { id: "alt2", name: "ALT2", profiles: 11 },
  { id: "alt3", name: "ALT3", profiles: 11 },
  { id: "alt4", name: "ALT4", profiles: 11 },
  { id: "alt5", name: "ALT5", profiles: 8 },
  { id: "alt6", name: "ALT6", profiles: 11 },
  { id: "alt7", name: "ALT7", profiles: 11 },
  { id: "alt8", name: "ALT8", profiles: 11 },
  { id: "alt9", name: "ALT9", profiles: 12 },
  { id: "exp", name: "EXP", profiles: 12 },
  { id: "fake-tls-auto-alt", name: "FAKE TLS AUTO ALT", profiles: 11 },
  { id: "fake-tls-auto-alt2", name: "FAKE TLS AUTO ALT2", profiles: 11 },
  { id: "fake-tls-auto-alt3", name: "FAKE TLS AUTO ALT3", profiles: 11 },
  { id: "fake-tls-auto-alt4", name: "FAKE TLS AUTO ALT4", profiles: 11 },
  { id: "fake-tls-auto", name: "FAKE TLS AUTO", profiles: 11 },
  { id: "simple-fake-alt", name: "SIMPLE FAKE ALT", profiles: 11 },
  { id: "simple-fake-alt2", name: "SIMPLE FAKE ALT2", profiles: 11 },
  { id: "simple-fake", name: "SIMPLE FAKE", profiles: 11 },
  { id: "general", name: "Стандартная", profiles: 11 },
]
