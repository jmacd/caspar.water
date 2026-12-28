variable "ipaddr" {
  description = "Hostname or IP of the septic station BBB"
  default     = "septicplaystation"
}

variable "ssh_user" {
  description = "SSH user on the BBB"
  default     = "root"
}

locals {
  ssh_key = pathexpand("~/.ssh/id_rsa")

  # Small config files: filename -> absolute destination path on the BBB.
  config_files = {
    "config.yaml"       = "/home/debian/etc/config.yaml"
    "collector.service" = "/etc/systemd/system/collector.service"
  }

  # Binaries: name -> source path relative to this module.  Destination
  # is always /home/debian/bin/${name}.
  binaries = {
    "collector" = "${path.module}/../../../collector/collector.bbb"
  }

  # Combined hash of every artifact: any change triggers stop + restart.
  artifact_hash = sha256(join("\n", concat(
    [for f in keys(local.config_files) : filesha256("${path.module}/${f}")],
    [for b in values(local.binaries) : filesha256(b)],
  )))
}

# Keep the existing dependency edge, but leave the running collector alone
# until all uploads have succeeded.  The final restart applies the new files.
resource "null_resource" "stop_services" {
  triggers = {
    artifact_hash = local.artifact_hash
  }
}

# Upload each small config file.  Re-runs only when that specific file changes.
resource "null_resource" "config_file" {
  for_each = local.config_files

  triggers = {
    src_hash = filesha256("${path.module}/${each.key}")
    dst      = each.value
  }

  depends_on = [null_resource.stop_services]

  connection {
    type        = "ssh"
    user        = var.ssh_user
    host        = var.ipaddr
    private_key = file(local.ssh_key)
  }

  provisioner "file" {
    source      = "${path.module}/${each.key}"
    destination = each.value
  }
}

# Upload binaries to a separate path so a failed transfer cannot corrupt the
# running executable.  Retries resume through brief network blips.
resource "null_resource" "binary" {
  for_each = local.binaries

  triggers = {
    src_hash = filesha256(each.value)
    name     = each.key
  }

  depends_on = [null_resource.stop_services]

  provisioner "local-exec" {
    command = <<-EOT
      set -euo pipefail
      for attempt in 1 2 3; do
        if rsync -tv -P --inplace --timeout=120 --no-owner --no-group \
          -e 'ssh -i ${local.ssh_key} -o ConnectTimeout=15 -o ServerAliveInterval=30 -o ServerAliveCountMax=6 -o StrictHostKeyChecking=accept-new' \
          ${each.value} \
          ${var.ssh_user}@${var.ipaddr}:/home/debian/bin/${each.key}.new; then
          exit 0
        fi
        if [ "$attempt" -lt 3 ]; then sleep 5; fi
      done
      echo 'Collector transfer failed after three attempts' >&2
      exit 1
    EOT
  }
}

# Final setup: atomically replace the binary, reload and restart.  Re-runs
# whenever any artifact changes.
resource "null_resource" "start_services" {
  triggers = {
    artifact_hash = local.artifact_hash
  }

  depends_on = [
    null_resource.config_file,
    null_resource.binary,
  ]

  connection {
    type        = "ssh"
    user        = var.ssh_user
    host        = var.ipaddr
    private_key = file(local.ssh_key)
  }

  provisioner "remote-exec" {
    inline = concat(
      ["set -e"],
      [for name in keys(local.binaries) :
        "chown root:root /home/debian/bin/${name}.new && chmod 0755 /home/debian/bin/${name}.new && mv -f /home/debian/bin/${name}.new /home/debian/bin/${name}"
      ],
      [
        "systemctl daemon-reload",
        "systemctl enable collector.service",
        "systemctl restart collector.service",
      ],
    )
  }
}
