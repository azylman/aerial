export default function WelcomeStep() {
  return (
    <section className="wizard-card" aria-labelledby="step-welcome-heading">
      <h1 id="step-welcome-heading" className="wizard-heading">
        Welcome
      </h1>
      <p className="wizard-subtitle">Name your assistant and verify your cluster is ready.</p>
    </section>
  );
}
