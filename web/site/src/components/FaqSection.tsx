import { Accordion, Text } from '@aerial/ui';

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
  return (
    <div className="flex flex-col gap-8" data-testid="faq-section">
      <div>
        <Text as="span" size="sm" tone="accent" weight="bold" uppercase className="mb-2 block">
          Technical FAQ
        </Text>
        <h2 className="mb-3 text-2xl sm:text-4xl font-extrabold leading-tight text-ink">
          Frequently Asked Questions
        </h2>
        <Text size="base" tone="muted" className="mb-8 max-w-[760px]">
          Answers to common technical questions about architecture, self-hosting, and autonomous safety.
        </Text>
      </div>

      <Accordion.Root
        defaultValue={[FAQ_ITEMS[0]!.id]}
        aria-label="Frequently Asked Questions"
        className="gap-4"
      >
        {FAQ_ITEMS.map((item) => (
          <Accordion.Item
            key={item.id}
            value={item.id}
            data-testid={`faq-item-${item.id}`}
          >
            <Accordion.Header>
              <Accordion.Trigger data-testid={`faq-btn-${item.id}`}>
                {item.question}
              </Accordion.Trigger>
            </Accordion.Header>
            <Accordion.Panel
              id={`faq-answer-${item.id}`}
              data-testid={`faq-answer-${item.id}`}
            >
              <div className="px-0.5 pt-3.5 pb-1.5 sm:px-2 sm:pb-2.5">
                <Text size="base" tone="muted">
                  {item.answer}
                </Text>
              </div>
            </Accordion.Panel>
          </Accordion.Item>
        ))}
      </Accordion.Root>
    </div>
  );
}
