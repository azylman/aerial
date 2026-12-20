# Deploy Aerial on Google Cloud

## Overview

This walkthrough provisions a private Aerial VM on Google Compute Engine (zero public ports) and opens a secure tunnel straight to the Setup Wizard.

Click **Start** below to pick a billing-enabled Google Cloud project and launch Aerial.

## Step 1: Select Project & Launch Aerial

Select or create a billing-enabled Google Cloud project:

<walkthrough-project-setup billing="true"></walkthrough-project-setup>

Then run the Cloud Shell launcher from the repository root (click the **Run in Cloud Shell** icon on the code block below):

```bash
gcloud config set project <walkthrough-project-id/>
./deploy/gcp/cloudshell/launch.sh
```

The launcher enables required APIs, creates a private VM with zero public ports, waits for Aerial to boot, and opens a secure tunnel to the Setup Wizard. Re-running it when your VM already exists reconnects straight to the tunnel. Pass `--help` to see region, zone, and machine-type overrides.

## Step 2: Complete the Setup Wizard

Keep the terminal open while completing setup. Once the launcher prints the Setup Wizard URL:

1. Open the printed Setup Wizard link, or click <walkthrough-editor-spotlight spotlightId="devshell-web-preview-button">Web Preview</walkthrough-editor-spotlight> (top right of Cloud Shell) -> **Preview on port 8080**.
2. Follow the Setup Wizard to connect Discord, GitHub, and your AI provider.

## Step 3: Teardown & Optional Setup

- **Tear Down**: Cleanly remove the VM and its supporting network resources anytime:
  ```bash
  ./deploy/gcp/cloudshell/teardown.sh
  ```
- **Optional Google Workspace setup**: To connect Gmail, Calendar, or Google Tasks, use the project-scoped Google Cloud Console links printed by `launch.sh` to configure your OAuth consent screen and credentials.
