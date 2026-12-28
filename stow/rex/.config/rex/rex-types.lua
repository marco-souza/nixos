---@meta

-- LuaLS definitions for the Rex API used by this config. Do not require this file.
-- https://www.superlogical.com/rex/docs/reference/lua

---@class Rex.ActionContext
---@field session_id? string
---@field block_id? string
---@field client_id? string
---@field origin? string
---@field server? string

---@class Rex.Action
---@field name string
---@field title string
---@field run fun(ctx: Rex.ActionContext, args: table<string, any>): any
---@field args? table<string, any> Argument types or JSON Schema.
---@field category? string
---@field description? string
---@field keywords? string
---@field repeats? boolean

---@class Rex.ExecOptions
---@field cwd? string
---@field env? table<string, string|false>
---@field clear_env? boolean
---@field stdin? string
---@field timeout? number Seconds before terminating the command.
---@field stdout? false
---@field stderr? false
---@field text? boolean

---@class Rex.ExecResult
---@field code integer
---@field signal? string
---@field stdout string
---@field stderr string
---@field timed_out boolean
---@field ok boolean

---@class Rex.SessionView
---@field label? string
---@field windows? Rex.WindowView[]

---@class Rex.WindowView
---@field layers? Rex.LayerView[]

---@class Rex.LayerView
---@field blocks? Rex.BlockView[]

---@class Rex.BlockView
---@field block_id string
---@field label? string

---@alias Rex.BlockTarget { session_id: string, block_id: string }
---@alias Rex.TerminalPwd { pwd?: string }
---@alias Rex.TerminalProcess { cwd?: string }
---@alias Rex.TerminalProcesses { foreground?: Rex.TerminalProcess, child?: Rex.TerminalProcess, ancestors?: Rex.TerminalProcess[] }

---@class Rex.PickItem
---@field id string
---@field title? string
---@field subtitle? string
---@field icon? string
---@field detail? string

---@class Rex.PickOptions
---@field title string
---@field items (string|Rex.PickItem)[]
---@field confirm? string
---@field timeout? number

---@alias Rex.PromptReason 'cancelled'|'timeout'|'no_client'|'unsupported'|'busy'|'failed'

rex = { session = {}, ui = {} }

---Bind a key or key sequence to a named action.
---@param key string
---@param action string
---@param args? table<string, any>
function rex.bind(key, action, args) end

---Register an action for the command palette, keybindings, and CLI.
---@param action Rex.Action
function rex.action(action) end

---Run a command without a shell.
---@param argv string[]
---@param opts? Rex.ExecOptions
---@return Rex.ExecResult? result
---@return string? err
function rex.exec(argv, opts) end

---Call a Rex server method. IDs are not inferred from the current action.
---@overload fun(method: 'com.superlogical.terminal.pwd', args: Rex.BlockTarget): Rex.TerminalPwd?, string?
---@overload fun(method: 'com.superlogical.terminal.process', args: Rex.BlockTarget): Rex.TerminalProcesses?, string?
---@param method string
---@param args? table<string, any>
---@return table? result
---@return string? err
function rex.call(method, args) end

---Read the session's windows, layers, and blocks.
---@param args { session_id?: string }
---@return Rex.SessionView? view
---@return string? err
function rex.session.view(args) end

---Ask the user to pick one item in the command palette.
---@param opts Rex.PickOptions
---@return string? id
---@return Rex.PromptReason? reason
---@return string? detail
function rex.ui.pick(opts) end
