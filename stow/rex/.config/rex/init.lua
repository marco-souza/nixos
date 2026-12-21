rex.bind("alt+h", "client.tab.previous")
rex.bind("alt+l", "client.tab.next")

-- vim-style pane navigation
rex.bind("cmd+h", "pane.focus.left")
rex.bind("cmd+j", "pane.focus.down")
rex.bind("cmd+k", "pane.focus.up")
rex.bind("cmd+l", "pane.focus.right")

-- vim-style pane splits
rex.bind("cmd+shift+h", "pane.split.left")
rex.bind("cmd+shift+j", "pane.split.down")
rex.bind("cmd+shift+k", "pane.split.up")
rex.bind("cmd+shift+l", "pane.split.right")

local function factory_cwd(ctx)
  if not ctx.session_id or not ctx.block_id then
    error("run this action from a terminal in the repository", 0)
  end
  local block = ctx.block_id
  local view, viewErr = rex.session.view({ session_id = ctx.session_id })
  if not viewErr then
    for _, window in ipairs(view.windows or {}) do
      for _, layer in ipairs(window.layers or {}) do
        for _, candidate in ipairs(layer.blocks or {}) do
          if candidate.label == "factory-console" then block = candidate.block_id end
        end
      end
    end
  end
  local cwd, err = rex.call("com.superlogical.terminal.pwd", {
    session_id = ctx.session_id,
    block_id = block,
  })
  if err then error(err, 0) end
  local path = cwd.pwd or ""
  if path == "" then
    local process, processErr = rex.call("com.superlogical.terminal.process", {
      session_id = ctx.session_id,
      block_id = block,
    })
    if processErr then error(processErr, 0) end
    local foreground = process.foreground or process.child
    path = foreground and foreground.cwd or ""
    if path == "" then
      for _, ancestor in ipairs(process.ancestors or {}) do
        if ancestor.cwd then path = ancestor.cwd end
      end
    end
  end
  path = path:gsub("^file://", "")
  if path == "" then error("cannot determine the repository path", 0) end
  return path
end

local function factory_exec(ctx, argv)
  local home = os.getenv("HOME") or ""
  local binary = os.getenv("FACTORY_BIN") or (home .. "/.local/bin/factory")
  argv[1] = binary
  local result, err = rex.exec(argv, { cwd = factory_cwd(ctx) })
  if result == nil then error(err, 0) end
  if not result.ok then error(result.stderr or result.stdout, 0) end
  return result.stdout
end

local function factory_job(ctx)
  if not ctx.session_id then error("run this action from a Factory job session", 0) end
  local session, err = rex.session.view({ session_id = ctx.session_id })
  if err then error(err, 0) end
  local id = (session.label or ""):match("^factory%-(.+)%-[0-9a-f]+$")
  if not id then error("this is not a Factory job session", 0) end
  return id
end

local function factory_command(ctx, args, command)
  local argv = { "factory", command, factory_job(ctx) }
  if args and args.value and args.value ~= "" then
    table.insert(argv, "--")
    table.insert(argv, args.value)
  end
  return { output = factory_exec(ctx, argv) }
end

rex.action {
  name = "factory_jobs",
  title = "Factory: List Jobs",
  category = "Factory",
  run = function(ctx)
    return { output = factory_exec(ctx, { "factory", "status" }) }
  end,
}

rex.action {
  name = "factory_open",
  title = "Factory: Reopen Job",
  category = "Factory",
  args = { value = "string" },
  run = function(ctx, args)
    return { output = factory_exec(ctx, { "factory", "run", args.value }) }
  end,
}

rex.action {
  name = "factory_status",
  title = "Factory: Show Job Status",
  category = "Factory",
  run = function(ctx) return factory_command(ctx, nil, "status") end,
}

rex.action {
  name = "factory_logs",
  title = "Factory: Show Worker Logs",
  category = "Factory",
  args = { value = "string?" },
  run = function(ctx, args)
    local argv = { "factory", "logs", factory_job(ctx) }
    if args and args.value and args.value ~= "" then table.insert(argv, args.value) end
    return { output = factory_exec(ctx, argv) }
  end,
}

rex.action {
  name = "factory_approve",
  title = "Factory: Approve",
  category = "Factory",
  run = function(ctx) return factory_command(ctx, nil, "approve") end,
}

rex.action {
  name = "factory_feedback",
  title = "Factory: Send Feedback",
  category = "Factory",
  args = { value = "string?" },
  run = function(ctx, args) return factory_command(ctx, args, "feedback") end,
}

rex.action {
  name = "factory_retry",
  title = "Factory: Retry or Resume",
  category = "Factory",
  run = function(ctx) return factory_command(ctx, nil, "run") end,
}

rex.action {
  name = "factory_discard",
  title = "Factory: Discard Job…",
  category = "Factory",
  run = function(ctx)
    local choice, err = rex.ui.pick {
      title = "Discard this Factory job?",
      items = {
        { id = "keep", title = "Keep job", icon = "star" },
        { id = "discard", title = "Discard job", subtitle = "Closes PR and deletes branches", icon = "package" },
      },
      confirm = "Confirm",
    }
    if err then error(err, 0) end
    if choice ~= "discard" then return { output = "Discard cancelled." } end
    local id = factory_job(ctx)
    return { output = factory_exec(ctx, { "factory", "discard", id, "--yes" }) }
  end,
}

rex.action {
  name = "factory_unblock",
  title = "Factory: Unblock",
  category = "Factory",
  args = { value = "string" },
  run = function(ctx, args) return factory_command(ctx, args, "unblock") end,
}
