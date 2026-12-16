from pathlib import Path
import re
import unittest


WORKFLOW = Path(__file__).resolve().parents[1] / "workflows" / "build-release.yml"
ROOT = WORKFLOW.parents[2]


def job(name):
    match = re.search(rf"^  {re.escape(name)}:\n((?:    [^\n]*\n|\n)*)", WORKFLOW.read_text(), re.MULTILINE)
    if match is None:
        raise AssertionError(f"workflow job {name} not found")
    return match.group(1)


class ReleaseWorkflowTests(unittest.TestCase):
    def test_binary_merge_checks_the_matrix_when_preview_preparation_is_skipped(self):
        merge_job = re.search(r"^  merge-binaries:\n((?:    [^\n]*\n|\n)*)", WORKFLOW.read_text(), re.MULTILINE)
        self.assertIsNotNone(merge_job)
        self.assertRegex(merge_job[1], r"(?m)^    needs: build-go-binaries$")
        self.assertRegex(
            merge_job[1],
            r"(?m)^    if:\s+(?:>-\s+)?(?:\$\{\{\s+)?!cancelled\(\)\s+&&\s+"
            r"needs\.build-go-binaries\.result\s+==\s+'success'(?:\s+\}\})?$",
        )

    def test_rolling_preview_promotion_is_serialized_after_publication(self):
        alias_job = re.search(r"^  publish-preview-alias:\n((?:    [^\n]*\n|\n)*)", WORKFLOW.read_text(), re.MULTILINE)
        self.assertIsNotNone(alias_job)
        config = alias_job[1]
        self.assertIn("needs: [prepare-preview, release]", config)
        self.assertIn("github.ref == format('refs/heads/{0}', vars.DEFAULT_BRANCH)", config)
        self.assertNotIn("refs/heads/main", config)
        self.assertIn("needs.release.result == 'success' || needs.prepare-preview.outputs.published == 'true'", config)
        self.assertIn("group: docker-preview-alias\n      cancel-in-progress: false", config)

    def test_docker_job_uses_release_dockerfile_and_linux_binaries(self):
        docker_job = re.search(r"^  build-docker:\n((?:    [^\n]*\n|\n)*)", WORKFLOW.read_text(), re.MULTILINE)
        self.assertIsNotNone(docker_job)
        self.assertIn("-f release.Dockerfile ", docker_job[1])
        self.assertIn("pattern: binary-linux-*\n          path: build/\n          merge-multiple: true", docker_job[1])
        self.assertNotIn("name: go-binaries", docker_job[1])
        self.assertNotIn("name: frontend-dist", docker_job[1])

    def test_default_branch_is_parameterised_across_release_jobs(self):
        text = WORKFLOW.read_text()
        self.assertNotIn("refs/heads/main", text)
        self.assertIn("format('refs/heads/{0}', vars.DEFAULT_BRANCH)", text)
        self.assertIn("DEFAULT_BRANCH: ${{ vars.DEFAULT_BRANCH }}", text)
        concurrency = re.search(r"(?ms)^concurrency:\n(.*?)^jobs:", text)
        self.assertIsNotNone(concurrency)
        self.assertIn("vars.DEFAULT_BRANCH", concurrency[1])
        for name in ("prepare-preview", "release", "build-docker", "publish-preview-alias"):
            with self.subTest(job=name):
                self.assertIn("vars.DEFAULT_BRANCH", job(name))

    def test_tag_release_pushes_version_and_latest_to_fork_image(self):
        docker = job("build-docker")
        self.assertIn("IMAGE=njmlp/sublink-plus", docker)
        self.assertNotIn("zerodeng/sublink-pro", docker)
        self.assertIn('TAGS=(-t "$IMAGE:$GITHUB_REF_NAME" -t "$IMAGE:latest")', docker)
        self.assertIn("refs/tags/v*)", docker)
        alias = job("publish-preview-alias")
        self.assertIn("IMAGE=njmlp/sublink-plus", alias)
        self.assertNotIn("zerodeng/sublink-pro", alias)

    def test_runtime_stages_do_not_copy_artifact_directories(self):
        for name in ("Dockerfile", "release.Dockerfile"):
            with self.subTest(dockerfile=name):
                runtime = re.split(r"^FROM\s", (ROOT / name).read_text(), flags=re.MULTILINE)[-1]
                self.assertNotRegex(runtime, r"(?m)^(?:COPY|ADD)\b[^\n]*[\t /](?:build|static)/?(?=[\t ]|$)")
