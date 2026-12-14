# HTTP and gRPC compatibility

The `contracts` job in [GitHub Actions](../.github/workflows/ci.yml) runs Buf 1.76.0 on `internal/conference/v1/conference.proto` and oasdiff 1.44.0 on `api.yaml` and `docs/analytics.openapi.yaml`. Buf checks style and uses the `FILE` rules to detect compatibility issues, including changes that break generated clients. oasdiff validates the documents and fails the comparison if it finds breaking changes at the `ERR` severity level. The workflow verifies the SHA-256 checksums of the downloaded tools. The runner processes the schemas with external OpenAPI reference resolution disabled. [Buf rules](https://buf.build/docs/breaking/rules/), [oasdiff checks](https://www.oasdiff.com/checks).

For a pull request, CI compares the base commit with the result of GitHub’s test merge. For a push to an existing branch, the base is the previous tip of that branch. For a new branch, CI uses the merge base with the default branch. On the first push to the default branch, CI validates the initial schemas. If the push contains multiple commits, CI also compares the branch tip with the first commit. For a new schema, compatibility tracking starts with the first version accepted into the repository.

To run the checks locally, install the CLI versions listed above. Run the following command from the project root, specifying the commit you want to compare the working tree against.

```sh
bash scripts/check-contracts.sh HEAD
```

For an initial version with no history, run `bash scripts/check-contracts.sh --initial`. It checks that all three schemas are present and valid. Application tests cover changes to authorization, idempotency, and booking creation semantics.
