type Draft = { text: string; reply: { id: string; text?: string; fileName?: string } | null };
const drafts = new Map<string, Draft>();

export function chatDraft(peer: string): Draft {
  const saved = drafts.get(peer);
  if (saved) return saved;
  const draft = $state<Draft>({ text: '', reply: null });
  drafts.set(peer, draft);
  return draft;
}

export function clearDrafts() { drafts.clear(); }
