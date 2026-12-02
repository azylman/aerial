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
      'Yes, Aerial is open-source software under the Apache-2.0 license and runs self-hosted on your own hardware. You pay only for the cloud LLM APIs or subscriptions you choose to connect, or run local models at zero API cost.',
  },
  {
    id: 'single-node-requirements',
    question: 'Do I need a multi-node Kubernetes cluster or a GPU to start?',
    answer:
      'No, a single Linux mini-PC or VPS runs the full stack via the single-node k3s bootstrap script in minutes. A dedicated GPU is optional and only accelerates local speech recognition, voice synthesis, and local model inference.',
  },
  {
    id: 'bring-your-own-llms',
    question: 'Can I use my existing Claude, OpenAI, or Gemini subscriptions or local models?',
    answer:
      'Yes, Aerial runs pluggable agent harnesses—Claude Code, OpenAI Codex, Google Antigravity, and Muse Code—across Anthropic, OpenAI, and Google Cloud providers. You configure preferred models, reasoning tiers, and local GGUF or ONNX models in your private configuration repository.',
  },
  {
    id: 'agent-safety',
    question: 'How do you keep autonomous agents from breaking the cluster or leaking secrets?',
    answer:
      'Agents work exclusively inside ephemeral scratch clones with read-only mounts for live repository state. An independent multi-agent code review panel and automated CI checks verify every pull request before Flux CD deploys changes. Infisical and External Secrets Operator inject credentials into scoped Kubernetes Secrets, keeping secrets out of Git and agent workspaces.',
  },
  {
    id: 'why-kubernetes-restate',
    question: 'Why Kubernetes and Restate instead of Docker Compose and SQLite?',
    answer:
      'Docker Compose loses in-flight multi-step workflows when processes crash or restart, whereas Restate provides durable execution backed by RocksDB. Kubernetes isolates decoupled services with declarative Gateway API routing and clean rollouts. PostgreSQL with pgvector handles concurrent multi-session memory storage without single-writer lock contention.',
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
