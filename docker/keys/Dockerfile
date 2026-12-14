FROM alpine:3.25
RUN apk add --no-cache openssl
COPY scripts/generate-dev-keys.sh /usr/local/bin/generate-dev-keys.sh
ENTRYPOINT ["/bin/sh", "-ec", "sh /usr/local/bin/generate-dev-keys.sh /keys && chown 65532:65532 /keys /keys/private.pem /keys/public.pem && cp /keys/public.pem /public/public.pem.tmp && chmod 0444 /public/public.pem.tmp && mv /public/public.pem.tmp /public/public.pem"]
