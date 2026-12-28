---
type: Runbook
title: Letting browsers upload to the R2 bucket
updated: 2026-12-28
---

# Letting browsers upload to the R2 bucket

The web app sends proof files straight to R2 with the link from `POST /evidence/upload-urls`. Browsers block that until the bucket names our web address in a CORS rule. Phone apps don't need it.

Do this once for each bucket.

1. In the Cloudflare dashboard, open **R2**, then the bucket, then **Settings**.
2. Under **CORS Policy**, choose **Add CORS policy** and open the **JSON** tab.
3. Paste this, with the right address:

```json
[
  {
    "AllowedOrigins": ["http://localhost:3000"],
    "AllowedMethods": ["PUT"],
    "AllowedHeaders": ["Content-Type", "If-None-Match", "x-amz-checksum-sha256"],
    "MaxAgeSeconds": 3600
  }
]
```

4. Save. It can take 30 seconds to apply.

`http://localhost:3000` is the web app on a developer's machine, so use it on the test bucket only. The production bucket gets the live web address and nothing else. Write the address without a slash or path at the end, or it won't match.

The headers are the ones the upload link signs (`PresignPut` in `internal/storage/r2.go`). If that list changes, change the rule too.

To check it, upload a JPG and a PDF from the web app. If the browser console mentions CORS, compare the address in the error with the rule.

Source: [Cloudflare's CORS page](https://developers.cloudflare.com/r2/buckets/cors/).
