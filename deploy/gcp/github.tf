# Lets the "publish images" GitHub Actions workflow (.github/workflows/image.yml)
# push to Artifact Registry without a service-account key: GitHub's OIDC token
# is exchanged through Workload Identity Federation for a short-lived token of
# a service account that can only write to this registry. Only pushes to main
# and tags of var.github_repository are trusted, not other branches or pull
# requests.

resource "google_iam_workload_identity_pool" "github" {
  workload_identity_pool_id = "${var.name}-github"
  display_name              = "GitHub Actions"
  depends_on                = [google_project_service.apis]
}

resource "google_iam_workload_identity_pool_provider" "github" {
  workload_identity_pool_id          = google_iam_workload_identity_pool.github.workload_identity_pool_id
  workload_identity_pool_provider_id = "github"
  display_name                       = "GitHub"

  attribute_mapping = {
    "google.subject"       = "assertion.sub"
    "attribute.repository" = "assertion.repository"
    "attribute.ref"        = "assertion.ref"
  }
  attribute_condition = <<-EOT
    assertion.repository == "${var.github_repository}" &&
    (assertion.ref == "refs/heads/main" || assertion.ref.startsWith("refs/tags/"))
  EOT

  oidc {
    issuer_uri = "https://token.actions.githubusercontent.com"
  }
}

resource "google_service_account" "github" {
  account_id   = "${var.name}-github"
  display_name = "GitHub Actions image publisher"
}

resource "google_artifact_registry_repository_iam_member" "github" {
  repository = google_artifact_registry_repository.images.name
  location   = google_artifact_registry_repository.images.location
  role       = "roles/artifactregistry.writer"
  member     = "serviceAccount:${google_service_account.github.email}"
}

resource "google_service_account_iam_member" "github" {
  service_account_id = google_service_account.github.name
  role               = "roles/iam.workloadIdentityUser"
  member             = "principalSet://iam.googleapis.com/${google_iam_workload_identity_pool.github.name}/attribute.repository/${var.github_repository}"
}
