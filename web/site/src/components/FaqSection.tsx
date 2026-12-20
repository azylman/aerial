import { useState } from 'react';

export interface FaqItem {
  id: string;
  question: string;
  answer: string;
}

export const FAQ_ITEMS: readonly FaqItem[] = [
  {
    id: 'is-it-free',
    question: 'Is Aerial free and open source?',
    answer:
      'Yes, Aerial is open-source software under the Apache-2.0 license and runs self-hosted on your own hardware. Agent turns require a cloud API key or subscription for one of the supported harnesses, while local GGUF and ONNX models handle auxiliary tasks like speech, ambient triage, and embeddings.',
  },
  {
    id: 'single-node-requirements',
    question: 'Do I need a multi-node Kubernetes cluster or a GPU to start?',
    answer:
      'No, you can run the full stack locally on macOS (Aerial.app + Lima), Windows (Aerial.exe + WSL2), Linux (aerial CLI + Lima VM), or 1-Click on Google Cloud—and the detailed docs also cover bare-host Linux server installs with native k3s. A dedicated GPU is optional and only accelerates auxiliary local speech recognition, voice synthesis, ambient triage, and embeddings.',
  },
  {
    id: 'bring-your-own-llms',
    question: 'Can I use my existing Claude, OpenAI, Gemini, or Muse subscriptions or local models?',
    answer:
      'Aerial runs pluggable cloud-backed agent harnesses—Claude Code, OpenAI Codex, Google Antigravity, and Muse Code—using your Anthropic, OpenAI, Google, or Muse API keys or subscriptions. You configure preferred models and reasoning tiers in your private configuration repository, while local GGUF and ONNX models handle auxiliary speech, ambient triage, and embedding tasks.',
  },
  {
    id: 'agent-safety',
    question: 'How do you keep autonomous agents from breaking the cluster or leaking secrets?',
    answer:
      'Agents work exclusively inside ephemeral scratch clones with read-only mounts for live repository state. An independent multi-agent code review panel and automated CI checks verify every pull request before Flux deploys changes. Infisical and External Secrets Operator inject credentials into scoped Kubernetes Secrets, keeping secrets out of Git and agent workspaces.',
  },
  {
    id: 'why-kubernetes-restate',
    question: 'Why Kubernetes and Restate instead of Docker Compose and SQLite?',
    answer:
      'Two reasons: sandboxing and batteries-included app primitives. Running agent tools inside a managed Kubernetes cluster with read-only mounts and secret scrubbing keeps them off your host OS. At the same time, Restate (durable workflows), NATS JetStream (message broker), Postgres 19 with pgvector, Infisical secrets, and Victoria observability come wired out of the box—so the apps you build run on the exact same stack Aerial itself uses.',
  },
  {
    id: 'multi-agent-support',
    question: 'Can I run multiple agents on different engines or personas?',
    answer:
      'Yes. One gateway and cluster can host your primary assistant alongside sibling agents—each running on its own CLI harness (Claude Code, OpenAI Codex, Google Antigravity, or Muse Code), persona rules, and dedicated Kubernetes ServiceAccount RBAC—while sharing memory, schedules, and atomic task claims.',
  },
  {
    id: 'bring-your-own-repos',
    question: 'Can I point Aerial at my own repositories and private configuration?',
    answer:
      'Yes, the Two-Repo GitOps model separates the public open-source engine from your private configuration repository holding personas, rules, and cluster manifests. You can connect any additional repositories for agents to inspect, build, and ship pull requests.',
  },
] as const;

export function FaqSection() {
  const [expandedId, setExpandedId] = useState<string | null>(FAQ_ITEMS[0]!.id);

  const toggleItem = (id: string) => {
    setExpandedId((prev) => (prev === id ? null : id));
  };

  return (
    <div className="faq-section" data-testid="faq-section">
      <div className="section-header">
        <span className="section-eyebrow">Technical FAQ</span>
        <h2 className="section-title">Frequently Asked Questions</h2>
        <p className="section-subtitle">
          Answers to common technical questions about architecture, self-hosting, and autonomous safety.
        </p>
      </div>

      <div className="faq-list" role="region" aria-label="Frequently Asked Questions">
        {FAQ_ITEMS.map((item) => {
          const isExpanded = expandedId === item.id;
          return (
            <div
              key={item.id}
              className={`faq-item ${isExpanded ? 'expanded' : ''}`}
              data-testid={`faq-item-${item.id}`}
            >
              <button
                type="button"
                className="faq-question-btn"
                onClick={() => toggleItem(item.id)}
                aria-expanded={isExpanded}
                aria-controls={`faq-answer-${item.id}`}
                data-testid={`faq-btn-${item.id}`}
              >
                <span className="faq-question-text">{item.question}</span>
                <span className="faq-chevron" aria-hidden="true">
                  {isExpanded ? '▲' : '▼'}
                </span>
              </button>
              {isExpanded && (
                <div
                  id={`faq-answer-${item.id}`}
                  className="faq-answer-panel"
                  data-testid={`faq-answer-${item.id}`}
                  role="region"
                >
                  <p>{item.answer}</p>
                </div>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}
