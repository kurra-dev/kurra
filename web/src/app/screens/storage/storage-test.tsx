import { Trans } from "@lingui/react/macro";

import { Button } from "@/components/button";
import { CodeBlock } from "@/components/code-block";
import { InlineAlert } from "@/components/inline-alert";
import {
  Panel,
  PanelBody,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@/components/panel";

import { useApiErrorCopy } from "../../lib/api-error-copy";
import { useTestBucket } from "../../lib/queries/storage";
import { Timestamp } from "../../lib/timestamp";
import { useStorageMessages } from "./storage.messages";

/**
 * Tests the saved configuration: whether kurra reaches the bucket, and whether registries can redirect downloads to it. The
 * signed link in the curl command is a bearer URL that expires within minutes, so the result is kept only in this panel.
 */
export function StorageTest({
  tenantId,
  canTest,
  zone,
}: {
  tenantId: string;
  canTest: boolean;
  zone: string;
}) {
  const t = useStorageMessages();
  const describe = useApiErrorCopy();
  const test = useTestBucket(tenantId);
  const result = test.data;
  const probe = result?.probe;
  return (
    <Panel aria-label={t.testTitle} data-slot="storage-test">
      <PanelHeader>
        <PanelTitle>{t.testTitle}</PanelTitle>
        <PanelDescription>{t.testDescription}</PanelDescription>
      </PanelHeader>
      {/* The action sits in the body, not the header strip, so the panel reads well in a narrow side column. */}
      <PanelBody className="grid justify-items-start gap-4">
        <Button
          loading={test.isPending}
          onClick={() => test.mutate()}
          {...(canTest ? {} : { unavailable: { reason: t.needsTest } })}
        >
          {t.testAction}
        </Button>
        <div
          className="grid w-full min-w-0 gap-4 empty:hidden"
          aria-live="polite"
        >
          {test.isError ? (
            <InlineAlert tone="error" insertion="dynamic">
              {t.testFailed(describe(test.error).reason)}
            </InlineAlert>
          ) : null}
          {result ? (
            <section
              className="grid gap-1"
              aria-labelledby="storage-test-connection"
            >
              <h3
                id="storage-test-connection"
                className="m-0 text-body-strong text-fg-default"
              >
                {t.testConnectionTitle}
              </h3>
              <p className="m-0 text-body text-fg-default">
                {result.ok ? t.testConnectionOk : t.testConnectionFailed}
              </p>
              {!result.ok && result.reason ? (
                <p className="m-0 text-small text-fg-muted">{result.reason}</p>
              ) : null}
            </section>
          ) : null}
          {/* Redirects only matter once kurra reaches the bucket. */}
          {result?.ok ? (
            <section
              className="grid gap-2"
              aria-labelledby="storage-test-redirect"
            >
              <h3
                id="storage-test-redirect"
                className="m-0 text-body-strong text-fg-default"
              >
                {t.testRedirectTitle}
              </h3>
              <p className="m-0 text-body text-fg-default">
                {result.can_presign
                  ? t.testRedirectSupported
                  : t.testRedirectUnsupported}
              </p>
              {!result.can_presign ? (
                <p className="m-0 text-small text-fg-muted">
                  {t.testRedirectAddEndpoint}
                </p>
              ) : probe ? (
                <>
                  <p className="m-0 text-small text-fg-muted">
                    {t.testCurlNote}
                  </p>
                  <CodeBlock
                    label={t.testCurlLabel}
                    code={probe.curl_command}
                    language="shell"
                    lineNumbers="off"
                  />
                  <p className="m-0 text-small text-fg-muted">
                    <Trans
                      id="object-storage.test-curl-expires-at"
                      comment="Note under the curl command. The placeholder slot is the time the link in the command expires, a few minutes after the test."
                    >
                      Anyone with this link can read a small test file until{" "}
                      <Timestamp iso={probe.expires_at} timeZone={zone} />.
                      Test again for a new link.
                    </Trans>
                  </p>
                </>
              ) : (
                <p className="m-0 text-small text-fg-muted">
                  {t.testProbeFailed}
                </p>
              )}
            </section>
          ) : null}
        </div>
      </PanelBody>
    </Panel>
  );
}
