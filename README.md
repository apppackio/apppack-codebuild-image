# AppPack Codebuild Image

A minimal image for used in AWS Codebuild by AppPack. It includes the code to manage the build process in the `builder` directory.

## Why?

Amazon will tell you that, to limit time spent in provisioning, you should use the latest [Codebuild standard image](https://github.com/aws/aws-codebuild-docker-images) for your build. Unfortunately, the latest standard images are often not [well](https://www.reddit.com/r/aws/comments/lxnq82/codebuild_provisioning_taking_30s_too_long/) [cached](https://github.com/aws/aws-codebuild-docker-images/issues/296#issuecomment-1184748374) on Codebuild leading to long provisioning times (over 30s).

To minimize this issue, we use this image which contains the minimal set of tools we use to perform app builds. It is not cached on the runners, but is small enough that the provisioning time is usually less than 25s.

## Deployment

Codebuild will pull the image with the tag `builder`. A release is canaried first and then promoted:

1. Push a tag in the form `vX.Y.Z`. CI publishes `:vX.Y.Z` and `:builder-canary` to ECR and writes the digest to the job summary. `:builder` is not touched.
2. Try the canary in the apppack-sandbox account: `aws codebuild start-build --project-name apppack-demo --image-override public.ecr.aws/d9q4v8a4/apppack-build:vX.Y.Z`
3. Run the **Promote** workflow (Actions tab, needs `release` environment approval) with `ref` = `vX.Y.Z`. It moves `:builder` to that image and records the digest it replaced in the job summary.
4. Rollback: run **Promote** again with `ref` = the previous `sha256:...` digest from the earlier run's summary.
