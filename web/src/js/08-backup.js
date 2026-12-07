  function backupPassword(confirmPassword) {
    return new Promise((resolve) => {
      const zh = typeof isZh === "function" ? isZh() : true, $ = (id) => document.getElementById(id);
      const dlg = $("backup-dialog"), form = $("backup-password-form"), first = $("backup-password"), second = $("backup-confirm"), error = $("backup-error"), cancel = $("backup-cancel");
      $("backup-dialog-title").textContent = confirmPassword ? (zh ? "设置备份口令" : "Set Backup Passphrase") : (zh ? "输入备份口令" : "Enter Backup Passphrase");
      const wrap = $("backup-confirm-wrap");
      if (wrap) { wrap.hidden = !confirmPassword; wrap.style.display = confirmPassword ? "" : "none"; }
      second.required = confirmPassword; error.textContent = first.value = second.value = "";
      const done = (value) => {
        first.value = second.value = "";
        if (dlg.open) { if (typeof window !== "undefined" && window.ownlineCloseDialog) window.ownlineCloseDialog(dlg); else dlg.close(); }
        resolve(value);
      };
      form.onsubmit = (e) => {
        e.preventDefault();
        if (first.value.length < 10 || (confirmPassword && first.value !== second.value)) {
          error.textContent = zh ? "口令长度至少 10 位，且两次输入必须一致。" : "Passphrase must be at least 10 characters and match.";
          return;
        }
        done(first.value);
      };
      cancel.onclick = () => done(null);
      dlg.oncancel = (e) => { e.preventDefault(); done(null); };
      if (typeof dlg.showModal !== "function") return resolve(null);
      dlg.showModal(); first.focus();
    });
  }

  function encodeBytes(bytes) {
    let text = "";
    for (let i = 0; i < bytes.length; i += 8192) text += String.fromCharCode.apply(null, bytes.subarray(i, i + 8192));
    return btoa(text);
  }
  function decodeBytes(value) {
    if (typeof value !== "string" || value.length > 2000000) throw new Error("Invalid backup");
    const str = atob(value), bytes = new Uint8Array(str.length);
    for (let i = 0; i < str.length; i++) bytes[i] = str.charCodeAt(i);
    return bytes;
  }
  async function backupKey(password, salt) {
    const material = await crypto.subtle.importKey("raw", new TextEncoder().encode(password), "PBKDF2", false, ["deriveKey"]);
    return crypto.subtle.deriveKey({ name: "PBKDF2", hash: "SHA-256", salt, iterations: 310000 }, material, { name: "AES-GCM", length: 256 }, false, ["encrypt", "decrypt"]);
  }
  async function encryptBackup(data, password) {
    const salt = crypto.getRandomValues(new Uint8Array(16)), iv = crypto.getRandomValues(new Uint8Array(12));
    const cipher = await crypto.subtle.encrypt({ name: "AES-GCM", iv }, await backupKey(password, salt), new TextEncoder().encode(JSON.stringify(data)));
    return { format: "ownline-node-backup", version: 1, kdf: "PBKDF2-SHA256", iterations: 310000, cipher: "AES-256-GCM", salt: encodeBytes(salt), iv: encodeBytes(iv), ciphertext: encodeBytes(new Uint8Array(cipher)) };
  }
  async function decryptBackup(data, password) {
    if (!data || data.format !== "ownline-node-backup" || data.version !== 1 || data.kdf !== "PBKDF2-SHA256" || data.iterations !== 310000 || data.cipher !== "AES-256-GCM") throw new Error("Unsupported backup format");
    const salt = decodeBytes(data.salt), iv = decodeBytes(data.iv), cipher = decodeBytes(data.ciphertext);
    if (salt.length !== 16 || iv.length !== 12 || cipher.length < 16) throw new Error("Invalid backup file");
    const plain = await crypto.subtle.decrypt({ name: "AES-GCM", iv }, await backupKey(password, salt), cipher);
    return JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(plain));
  }

  function initBackup() {
    const note = document.getElementById("backup-note"), file = document.getElementById("backup-file");
    const hasCrypto = () => Boolean(window.isSecureContext && window.crypto && crypto.subtle);
    document.getElementById("backup-export").onclick = async () => {
      const zh = typeof isZh === "function" ? isZh() : true;
      if (!hasCrypto()) { note.textContent = zh ? "请通过受保护的 HTTPS 连接访问，以便在本地创建加密备份。" : "Access over HTTPS is required to encrypt backups locally."; return; }
      let password = await backupPassword(true);
      if (!password) return;
      try {
        const source = await jsonRequest("/api/backup");
        if (!source.ok || !Array.isArray(source.nodes)) throw new Error("invalid backup response");
        const url = URL.createObjectURL(new Blob([JSON.stringify(await encryptBackup(source, password))], { type: "application/json" }));
        const a = Object.assign(document.createElement("a"), { href: url, download: "ownline-node-backup.json" });
        document.body.appendChild(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(url), 60000);
        note.textContent = zh ? "已生成加密备份文件，请妥善保存备份文件与口令。" : "Encrypted backup downloaded. Keep the file and passphrase safe.";
        if (typeof toast === "function") toast(zh ? "加密备份已导出" : "Encrypted backup exported");
      } catch (_) { note.textContent = zh ? "导出备份失败，请检查网络连接后重试。" : "Backup export failed. Check your connection and retry."; }
      finally { password = ""; }
    };
    document.getElementById("backup-restore").onclick = () => file.click();
    file.onchange = async () => {
      const zh = typeof isZh === "function" ? isZh() : true, selected = file.files[0]; file.value = "";
      if (!selected) return;
      if (!hasCrypto()) { note.textContent = zh ? "请通过受保护的 HTTPS 连接访问，以便解密恢复备份。" : "Access over HTTPS is required to decrypt and restore backups."; return; }
      if (selected.size > 2000000) { note.textContent = zh ? "备份文件超出大小上限。" : "Backup file exceeds size limit."; return; }
      let data;
      try { data = JSON.parse(await selected.text()); } catch (_) { note.textContent = zh ? "请选择有效的加密备份 JSON 文件。" : "Select a valid encrypted backup JSON file."; return; }
      let password = await backupPassword(false);
      if (!password) return;
      try { data = await decryptBackup(data, password); }
      catch (_) { note.textContent = zh ? "解密失败：备份口令错误或文件已损坏。" : "Decryption failed: wrong passphrase or corrupted file."; return; }
      finally { password = ""; }
      if (!data || !Array.isArray(data.nodes) || !data.nodes.length) { note.textContent = zh ? "该文件不是有效的节点备份数据。" : "Invalid node backup payload."; return; }
      const date = typeof data.exported_at === "string" ? data.exported_at : (zh ? "未知" : "Unknown");
      const message = zh
        ? `备份时间：${date}\n包含节点：${data.nodes.length} 个\n恢复将覆盖当前节点列表与订阅令牌，不会恢复远端主机软件、管理员密码或流量阈值设置，客户端可能需要重新拉取订阅。`
        : `Exported: ${date}\nNodes: ${data.nodes.length}\nRestoring replaces the current node list and subscription token. Clients may need to refresh subscriptions.`;
      const ux = typeof OwnlineUxTracker !== "undefined" ? OwnlineUxTracker : null;
      if (ux) ux.setRedline("backup_restore");
      const confirmed = typeof dialog === "function" ? await dialog({ title: zh ? "确认恢复节点配置？" : "Restore Node Configuration?", message, confirmText: zh ? "确认恢复" : "Restore", danger: true }) : window.confirm(message);
      if (!confirmed) { if (ux) ux.finishEpisode("cancelled", { redline: "backup_restore" }); return; }
      try {
        const res = await jsonRequest("/api/restore", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data) });
        if (!res.ok) throw new Error("restore failed");
        if (ux) ux.finishEpisode("completed", { redline: "backup_restore" });
        note.textContent = zh ? "节点配置已恢复，请核对各服务器连通状态与流量保护设置。" : "Node configuration restored.";
        if (typeof toast === "function") toast(zh ? "节点配置已恢复" : "Configuration restored");
        refreshState(); fetchLogs();
      } catch (_) { note.textContent = zh ? "恢复未完成，部分变更可能已写入，请检查服务器状态。" : "Restore incomplete; please verify server status."; }
    };
  }
