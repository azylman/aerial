// Shared by the Go server launcher and the Playwright config/specs.

/** Port the real setup-wizard binary listens on during the suite. */
export const E2E_PORT = 4389;

export const BASE_URL = `http://127.0.0.1:${E2E_PORT}`;
