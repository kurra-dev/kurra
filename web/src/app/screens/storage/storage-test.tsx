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
 * Tests the saved configuration and shows both answers: whether kurra reaches the bucket through its endpoint, and the signed
 * test link for the public endpoint, which kurra does not open itself: a curl command checks it from a client network. The
 * probe link is a bearer URL that expires within minutes, so the result is kept only in this panel.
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
  const check = result?.public_endpoint;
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
          {result && check ? (
            <>
              <section
                className="grid gap-1"
                aria-labelledby="storage-test-endpoint"
              >
                <h3
                  id="storage-test-endpoint"
                  className="m-0 text-body-strong text-fg-default"
                >
                  {t.testEndpointTitle}
                </h3>
                <p className="m-0 text-body text-fg-default">
                  {result.ok ? t.testEndpointOk : t.testEndpointFailed}
                </p>
                {!result.ok && result.reason ? (
                  <p className="m-0 text-small text-fg-muted">
                    {result.reason}
                  </p>
                ) : null}
                <p className="m-0 text-small text-fg-muted">
                  {result.can_presign ? t.testCanPresign : t.testCannotPresign}
                </p>
              </section>

              <section
                className="grid gap-2"
                aria-labelledby="storage-test-public"
              >
                <h3
                  id="storage-test-public"
                  className="m-0 text-body-strong text-fg-default"
                >
                  {t.testPublicTitle}
                </h3>
                <p className="m-0 text-body text-fg-default">
                  {t.testPublicStatus(check.status)}
                </p>
                {check.host ? (
                  <p className="m-0 text-small text-fg-muted">
                    {t.testPublicHost(check.host)}
                  </p>
                ) : null}
                <p className="m-0 text-small text-fg-muted">{check.message}</p>
                {check.curl_command ? (
                  <>
                    <CodeBlock
                      label={t.testCurlLabel}
                      code={check.curl_command}
                      language="shell"
                      lineNumbers="off"
                    />
                    <p className="m-0 text-small text-fg-muted">
                      {t.testCurlNote}
                    </p>
                    <p className="m-0 text-small text-fg-muted">
                      {check.probe_expires_at ? (
                        <Trans
                          id="object-storage.test-curl-expires-at"
                          comment="Note under the curl command. The placeholder slot is the time the link in the command expires, a few minutes after the test."
                        >
                          The link in this command expires a few minutes after
                          the test, at{" "}
                          <Timestamp
                            iso={check.probe_expires_at}
                            timeZone={zone}
                          />
                          . Click test connection again for a new one.
                        </Trans>
                      ) : (
                        t.testCurlExpires
                      )}
                    </p>
                  </>
                ) : null}
              </section>
            </>
          ) : null}
        </div>
      </PanelBody>
    </Panel>
  );
}
