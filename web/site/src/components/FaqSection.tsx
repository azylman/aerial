import { useState } from 'react';
import { Card, cn } from '@aerial/ui';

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
      'Yes, Aerial is open-source software under the Apache-2.0 license and runs self-hosted on your own hardware. Agent turns require a cloud API key or subscription for one of the supported harnesses, while optional local-ML sidecars can handle auxiliary speech and audio tasks.',
  },
  {
    id: 'single-node-requirements',
    question: 'Do I need a multi-node Kubernetes cluster or a GPU to start?',
    answer:
      'No, you can run the full stack locally on macOS, Windows, Linux, or 1-Click on Google Cloud—and the docs also cover bare-host Linux server installs. A dedicated GPU is optional and only needed if you add local speech or vision sidecars.',
  },
  {
    id: 'bring-your-own-llms',
    question: 'Can I use my existing Claude, OpenAI, Gemini, or Muse subscriptions or local models?',
    answer:
      'Aerial runs pluggable cloud-backed agent harnesses—Claude Code, OpenAI Codex, Google Antigravity, and Muse Code—using your Anthropic, OpenAI, Google, or Muse API keys or subscriptions. You can switch engines and model tiers in the Setup Wizard or by asking Aerial in Discord, and optional local-ML sidecars can be added for speech or ambient audio.',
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
    <div className="flex flex-col gap-8" data-testid="faq-section">
      <div>
        <span className="mb-2 block text-[0.8125rem] font-bold uppercase tracking-[0.1em] text-accent">
          Technical FAQ
        </span>
        <h2 className="mb-3 text-[clamp(1.75rem,3.5vw,2.5rem)] font-extrabold leading-[1.2] text-ink">
          Frequently Asked Questions
        </h2>
        <p className="mb-8 max-w-[760px] text-[1.0625rem] leading-[1.6] text-ink-muted">
          Answers to common technical questions about architecture, self-hosting, and autonomous safety.
        </p>
      </div>

      <div className="flex flex-col gap-4" role="region" aria-label="Frequently Asked Questions">
        {FAQ_ITEMS.map((item) => {
          const isExpanded = expandedId === item.id;
          return (
            <Card
              key={item.id}
              variant="glass"
              size="md"
              className={cn(
                'gap-0 overflow-hidden rounded-xl border-[0.5px] bg-[var(--ae-glass-card)] p-0 backdrop-blur-md transition-[border-color] duration-150 ease-out hover:border-accent',
                isExpanded ? 'expanded border-accent' : 'border-[var(--ae-glass-hairline)]',
              )}
              data-testid={`faq-item-${item.id}`}
            >
              <button
                type="button"
                className="flex w-full cursor-pointer items-center gap-4 border-none bg-transparent px-[1.15rem] py-4 text-left text-ink transition-[background-color] duration-150 ease-out hover:bg-surface-elevated sm:px-6 sm:py-5"
                onClick={() => toggleItem(item.id)}
                aria-expanded={isExpanded}
                aria-controls={`faq-answer-${item.id}`}
                data-testid={`faq-btn-${item.id}`}
              >
                <span className="flex-1 text-[1.05rem] font-bold leading-[1.4] text-ink">{item.question}</span>
                <span
                  className="shrink-0 text-xs text-ink-muted transition-[transform] duration-150 ease-out"
                  aria-hidden="true"
                >
                  {isExpanded ? '▲' : '▼'}
                </span>
              </button>
              {isExpanded && (
                <div
                  id={`faq-answer-${item.id}`}
                  className="border-t border-border bg-surface-elevated/30 px-[1.15rem] pb-[1.15rem] sm:px-6 sm:pb-6"
                  data-testid={`faq-answer-${item.id}`}
                  role="region"
                >
                  <p className="pt-4 text-[0.9375rem] leading-[1.65] text-ink-muted">{item.answer}</p>
                </div>
              )}
            </Card>
          );
        })}
      </div>
    </div>
  );
}
