locals {
  collector_staging = "${local.base_dir}/collector-staging"
  collector_config  = "${path.module}/dist/collector.yaml"
  collector_service = "${path.module}/dist/collector.service"
  collector_env     = "${path.module}/dist/collector.env"
  collector_timer   = "${path.module}/collector-retry.timer"
  collector_binary  = "${path.module}/../../../collector/collector.arm64"
}

resource "local_file" "collector_config" {
  filename        = local.collector_config
  file_permission = "0644"
  content = templatefile("${path.module}/collector.yaml.tftpl", {
    archive_dir        = var.water_data_dir
    septic_archive_dir = var.septic_data_dir
  })
}

resource "local_file" "collector_service" {
  filename        = local.collector_service
  file_permission = "0644"
  content = templatefile("${path.module}/collector.service.tftpl", {
    archive_dir        = var.water_data_dir
    septic_archive_dir = var.septic_data_dir
    user               = var.user
  })
}

resource "local_sensitive_file" "collector_env" {
  filename        = local.collector_env
  file_permission = "0600"
  content         = "INFLUXD_TOKEN=${jsonencode(var.collector_influxdb_token)}\n"
}

# Separate from the pond deployment so the collector can be rolled out before
# any pumphouse change, without restarting staging or production ponds.
resource "null_resource" "collector" {
  depends_on = [
    local_file.collector_config,
    local_file.collector_service,
    local_sensitive_file.collector_env,
  ]

  lifecycle {
    precondition {
      condition     = length(trimspace(var.collector_influxdb_token)) > 0 && !strcontains(var.collector_influxdb_token, "\n") && !strcontains(var.collector_influxdb_token, "\r")
      error_message = "Set collector_influxdb_token to the existing production InfluxDB write token (one line) before deploying the Watershop collector."
    }

    precondition {
      condition     = fileexists(local.collector_binary)
      error_message = "Build collector/collector.arm64 with make -C collector collector.arm64 before deploying the Watershop collector."
    }
  }

  triggers = {
    config_hash  = sha256(local_file.collector_config.content)
    service_hash = sha256(local_file.collector_service.content)
    timer_hash   = filesha256(local.collector_timer)
    token_hash   = sha256(var.collector_influxdb_token)
    binary_hash  = fileexists(local.collector_binary) ? filesha256(local.collector_binary) : ""
    host         = var.host
    user         = var.user
  }

  connection {
    type  = "ssh"
    user  = var.user
    agent = true
    host  = var.host
  }

  provisioner "remote-exec" {
    inline = [
      "set -e",
      "mkdir -p ${local.base_dir}",
      "install -d -m 0700 ${local.collector_staging}",
    ]
  }

  provisioner "file" {
    source      = local_file.collector_config.filename
    destination = "${local.collector_staging}/config.yaml"
  }

  provisioner "file" {
    source      = local_file.collector_service.filename
    destination = "${local.collector_staging}/collector.service"
  }

  provisioner "file" {
    source      = local.collector_timer
    destination = "${local.collector_staging}/collector-retry.timer"
  }

  provisioner "file" {
    source      = local_sensitive_file.collector_env.filename
    destination = "${local.collector_staging}/collector.env"
  }

  # Upload to user-owned staging, then atomically replace the executable below.
  # The running collector keeps its old inode until systemctl restarts it.
  provisioner "local-exec" {
    command = <<-EOT
      set -e
      rsync -tv -P --inplace --timeout=120 --no-owner --no-group \
        -e 'ssh -o BatchMode=yes -o ConnectTimeout=15 -o ServerAliveInterval=30 -o StrictHostKeyChecking=accept-new' \
        ${local.collector_binary} \
        ${var.user}@${var.host}:${local.collector_staging}/collector
    EOT
  }

  provisioner "remote-exec" {
    inline = [
      "set -e",
      "sudo install -d -o root -g root -m 0755 /etc/caspar-water-collector",
      "sudo install -o root -g root -m 0644 ${local.collector_staging}/config.yaml /etc/caspar-water-collector/config.yaml",
      "sudo install -o root -g root -m 0600 ${local.collector_staging}/collector.env /etc/caspar-water-collector/collector.env",
      "sudo install -o root -g root -m 0644 ${local.collector_staging}/collector.service /etc/systemd/system/collector.service",
      "sudo install -o root -g root -m 0644 ${local.collector_staging}/collector-retry.timer /etc/systemd/system/collector-retry.timer",
      "sudo install -o root -g root -m 0755 ${local.collector_staging}/collector /usr/local/bin/caspar-water-collector.new",
      "sudo mv -f /usr/local/bin/caspar-water-collector.new /usr/local/bin/caspar-water-collector",
      "rm ${local.collector_staging}/config.yaml ${local.collector_staging}/collector.service ${local.collector_staging}/collector-retry.timer ${local.collector_staging}/collector.env ${local.collector_staging}/collector",
      "rmdir ${local.collector_staging}",
      "sudo systemctl daemon-reload",
      "sudo systemctl enable collector.service",
      "sudo systemctl enable --now collector-retry.timer",
      "sudo systemctl restart collector.service",
    ]
  }
}
