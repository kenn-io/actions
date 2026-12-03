// @ts-check
import artifact from "@actions/artifact";
import * as core from "@actions/core";
import { uploadTestReport } from "./report.mjs";

async function main() {
  try {
    const result = await uploadTestReport(
      {
        kind: core.getInput("kind") || "gotestsum",
        suite: core.getInput("suite", { required: true }),
        patterns: core.getInput("path", { required: true }),
        jobId: core.getInput("job-id"),
        attempt: process.env.GITHUB_RUN_ATTEMPT ?? "",
        retentionDays: core.getInput("retention-days"),
        maxTestSeconds: core.getInput("max-test-seconds"),
        slowTestAllowlist: core.getInput("slow-test-allowlist"),
        slowTestMode: core.getInput("slow-test-mode"),
      },
      {
        uploader: artifact,
        info: core.info,
        warning: core.warning,
        writeSummary: process.env.GITHUB_STEP_SUMMARY
          ? async (markdown) => {
              await core.summary.addRaw(markdown).write();
            }
          : undefined,
        onUploaded: ({ name, id }) => {
          core.setOutput("artifact-name", name);
          core.setOutput("artifact-id", id);
        },
      }
    );
    if (!result.uploaded) {
      core.setOutput("artifact-name", result.name);
      core.setOutput("artifact-id", result.id);
    }
  } catch (error) {
    core.setFailed(error instanceof Error ? error.message : String(error));
  }
}

void main();
