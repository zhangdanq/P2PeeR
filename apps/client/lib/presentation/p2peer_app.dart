import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:file_selector/file_selector.dart';
import 'package:flutter/material.dart';
import 'package:p2peer_core/p2peer_core.dart';
import 'package:xterm/xterm.dart';

import 'p2peer_theme.dart';

class P2PeerApp extends StatefulWidget {
  const P2PeerApp({
    required this.controller,
    required this.fileTransfer,
    required this.terminalFactory,
    super.key,
  });

  final P2PeerController controller;
  final FileTransferPort fileTransfer;
  final TerminalPortFactory terminalFactory;

  @override
  State<P2PeerApp> createState() => _P2PeerAppState();
}

class _P2PeerAppState extends State<P2PeerApp> {
  late ClientSnapshot snapshot = widget.controller.snapshot;
  StreamSubscription<ClientSnapshot>? subscription;

  @override
  void initState() {
    super.initState();
    subscription = widget.controller.changes.listen((value) {
      if (mounted) setState(() => snapshot = value);
    });
  }

  @override
  void dispose() {
    subscription?.cancel();
    widget.controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      debugShowCheckedModeBanner: false,
      title: 'P2PeeR',
      theme: buildP2PeerTheme(),
      home:
          snapshot.phase == ClientPhase.signedOut ||
              snapshot.phase == ClientPhase.authenticating ||
              (snapshot.phase == ClientPhase.failed && snapshot.nodes.isEmpty)
          ? _LoginScreen(controller: widget.controller, snapshot: snapshot)
          : _AdaptiveShell(
              controller: widget.controller,
              fileTransfer: widget.fileTransfer,
              terminalFactory: widget.terminalFactory,
              snapshot: snapshot,
            ),
    );
  }
}

class _LoginScreen extends StatefulWidget {
  const _LoginScreen({required this.controller, required this.snapshot});

  final P2PeerController controller;
  final ClientSnapshot snapshot;

  @override
  State<_LoginScreen> createState() => _LoginScreenState();
}

class _LoginScreenState extends State<_LoginScreen> {
  final username = TextEditingController(text: 'alice');
  final password = TextEditingController(text: 'passw0rd');

  @override
  void dispose() {
    username.dispose();
    password.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final loading = widget.snapshot.phase == ClientPhase.authenticating;
    return Scaffold(
      body: LayoutBuilder(
        builder: (context, constraints) {
          final wide = constraints.maxWidth >= 820;
          final brand = const _BrandStory();
          final form = Center(
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 430),
              child: Padding(
                padding: const EdgeInsets.all(34),
                child: AutofillGroup(
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      const _Kicker('PRIVATE ACCESS'),
                      const SizedBox(height: 13),
                      Text(
                        '连接你的私有网络',
                        style: Theme.of(context).textTheme.headlineMedium,
                      ),
                      const SizedBox(height: 8),
                      const Text(
                        '登录只负责设备发现，文件与终端数据通过端到端 P2P 通道传输。',
                        style: TextStyle(color: P2PeerColors.quiet),
                      ),
                      const SizedBox(height: 26),
                      TextField(
                        controller: username,
                        autofillHints: const [AutofillHints.username],
                        decoration: const InputDecoration(labelText: '账号'),
                      ),
                      const SizedBox(height: 14),
                      TextField(
                        controller: password,
                        obscureText: true,
                        autofillHints: const [AutofillHints.password],
                        onSubmitted: (_) => _submit(),
                        decoration: const InputDecoration(labelText: '密码'),
                      ),
                      const SizedBox(height: 18),
                      FilledButton.icon(
                        onPressed: loading ? null : _submit,
                        iconAlignment: IconAlignment.end,
                        icon: loading
                            ? const SizedBox.square(
                                dimension: 16,
                                child: CircularProgressIndicator(
                                  strokeWidth: 2,
                                ),
                              )
                            : const Icon(Icons.arrow_forward_rounded),
                        label: Text(loading ? '正在建立安全会话' : '进入 P2PeeR'),
                      ),
                      if (widget.snapshot.error.isNotEmpty) ...[
                        const SizedBox(height: 14),
                        Text(
                          widget.snapshot.error,
                          style: const TextStyle(color: Color(0xFFB84B43)),
                        ),
                      ],
                      const SizedBox(height: 13),
                      const Row(
                        mainAxisAlignment: MainAxisAlignment.center,
                        children: [
                          Icon(
                            Icons.verified_user_outlined,
                            size: 15,
                            color: P2PeerColors.quiet,
                          ),
                          SizedBox(width: 6),
                          Text(
                            '凭据只用于当前控制面认证',
                            style: TextStyle(
                              fontSize: 11,
                              color: P2PeerColors.quiet,
                            ),
                          ),
                        ],
                      ),
                    ],
                  ),
                ),
              ),
            ),
          );
          if (wide) {
            return Row(
              children: [
                Expanded(flex: 11, child: brand),
                Expanded(flex: 9, child: form),
              ],
            );
          }
          return Column(
            children: [
              SizedBox(height: constraints.maxHeight * .38, child: brand),
              Expanded(child: form),
            ],
          );
        },
      ),
    );
  }

  Future<void> _submit() async {
    try {
      await widget.controller.signIn(username.text.trim(), password.text);
    } catch (_) {}
  }
}

class _BrandStory extends StatelessWidget {
  const _BrandStory();

  @override
  Widget build(BuildContext context) {
    return ColoredBox(
      color: P2PeerColors.forest,
      child: Stack(
        children: [
          const Positioned(right: -130, bottom: -140, child: _OrbitGraphic()),
          Padding(
            padding: const EdgeInsets.all(48),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const _Wordmark(light: true),
                const Spacer(),
                const _Kicker('YOUR NETWORK. YOUR RULES.', light: true),
                const SizedBox(height: 18),
                Text(
                  '让每一台设备，\n都像在身边。',
                  style: Theme.of(context).textTheme.headlineLarge?.copyWith(
                    color: Colors.white,
                    height: .98,
                  ),
                ),
                const SizedBox(height: 18),
                ConstrainedBox(
                  constraints: const BoxConstraints(maxWidth: 520),
                  child: const Text(
                    '不开放家庭端口，不把文件交给第三方。安全访问你的设备、文件和终端。',
                    style: TextStyle(color: Color(0xFFA8C0B5), height: 1.7),
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _AdaptiveShell extends StatefulWidget {
  const _AdaptiveShell({
    required this.controller,
    required this.fileTransfer,
    required this.terminalFactory,
    required this.snapshot,
  });

  final P2PeerController controller;
  final FileTransferPort fileTransfer;
  final TerminalPortFactory terminalFactory;
  final ClientSnapshot snapshot;

  @override
  State<_AdaptiveShell> createState() => _AdaptiveShellState();
}

class _AdaptiveShellState extends State<_AdaptiveShell> {
  int selectedIndex = 0;

  @override
  Widget build(BuildContext context) {
    final pages = [
      _OverviewPage(controller: widget.controller, snapshot: widget.snapshot),
      _FilesPage(snapshot: widget.snapshot, fileTransfer: widget.fileTransfer),
      _TerminalPage(
        terminalFactory: widget.terminalFactory,
        connected: widget.snapshot.phase == ClientPhase.connected,
      ),
    ];
    return LayoutBuilder(
      builder: (context, constraints) {
        final desktop = constraints.maxWidth >= 840;
        final body = IndexedStack(index: selectedIndex, children: pages);
        if (!desktop) {
          return Scaffold(
            body: SafeArea(child: body),
            bottomNavigationBar: NavigationBar(
              selectedIndex: selectedIndex,
              onDestinationSelected: (value) =>
                  setState(() => selectedIndex = value),
              destinations: const [
                NavigationDestination(
                  icon: Icon(Icons.grid_view_rounded),
                  label: '概览',
                ),
                NavigationDestination(
                  icon: Icon(Icons.folder_outlined),
                  label: '文件',
                ),
                NavigationDestination(
                  icon: Icon(Icons.terminal_rounded),
                  label: '终端',
                ),
              ],
            ),
          );
        }
        return Scaffold(
          body: Row(
            children: [
              _DesktopSidebar(
                selectedIndex: selectedIndex,
                account: widget.snapshot.account,
                onSelected: (value) => setState(() => selectedIndex = value),
              ),
              Expanded(child: body),
            ],
          ),
        );
      },
    );
  }
}

class _DesktopSidebar extends StatelessWidget {
  const _DesktopSidebar({
    required this.selectedIndex,
    required this.account,
    required this.onSelected,
  });

  final int selectedIndex;
  final String account;
  final ValueChanged<int> onSelected;

  @override
  Widget build(BuildContext context) {
    return Container(
      width: 216,
      color: P2PeerColors.forest,
      padding: const EdgeInsets.fromLTRB(18, 28, 18, 20),
      child: Column(
        children: [
          const Padding(
            padding: EdgeInsets.symmetric(horizontal: 8),
            child: _Wordmark(light: true),
          ),
          const SizedBox(height: 42),
          _NavItem(
            icon: Icons.grid_view_rounded,
            label: '概览',
            selected: selectedIndex == 0,
            onTap: () => onSelected(0),
          ),
          _NavItem(
            icon: Icons.folder_outlined,
            label: '文件',
            selected: selectedIndex == 1,
            onTap: () => onSelected(1),
          ),
          _NavItem(
            icon: Icons.terminal_rounded,
            label: '终端',
            selected: selectedIndex == 2,
            onTap: () => onSelected(2),
          ),
          const Spacer(),
          const _SecurityTile(),
          const SizedBox(height: 14),
          Row(
            children: [
              CircleAvatar(
                radius: 18,
                backgroundColor: P2PeerColors.mint,
                foregroundColor: P2PeerColors.ink,
                child: Text(account.isEmpty ? 'P' : account[0].toUpperCase()),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      account,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(
                        color: Colors.white,
                        fontWeight: FontWeight.w700,
                        fontSize: 12,
                      ),
                    ),
                    const Text(
                      '安全会话已建立',
                      style: TextStyle(color: Color(0xFF729085), fontSize: 10),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _OverviewPage extends StatelessWidget {
  const _OverviewPage({required this.controller, required this.snapshot});

  final P2PeerController controller;
  final ClientSnapshot snapshot;

  @override
  Widget build(BuildContext context) {
    final connection = snapshot.connection;
    return _PageFrame(
      kicker: 'CONTROL CENTER',
      title: '设备控制中心',
      connected: snapshot.phase == ClientPhase.connected,
      child: ListView(
        padding: const EdgeInsets.fromLTRB(28, 22, 28, 46),
        children: [
          _ConnectionHero(snapshot: snapshot),
          const SizedBox(height: 16),
          LayoutBuilder(
            builder: (context, constraints) {
              final columns = constraints.maxWidth > 980 ? 3 : 1;
              final width = columns == 3
                  ? (constraints.maxWidth - 32) / 3
                  : constraints.maxWidth;
              return Wrap(
                spacing: 16,
                runSpacing: 16,
                children: [
                  _MetricCard(
                    width: width,
                    icon: Icons.dns_outlined,
                    value: '${snapshot.nodes.where((n) => n.isOnline).length}',
                    label: '在线设备',
                  ),
                  _MetricCard(
                    width: width,
                    icon: Icons.folder_copy_outlined,
                    value: '${connection?.catalog.length ?? 0}',
                    label: '共享文件',
                  ),
                  _MetricCard(
                    width: width,
                    icon: Icons.hub_outlined,
                    value: connection == null ? 'Idle' : 'Direct',
                    label: '传输路径',
                  ),
                ],
              );
            },
          ),
          const SizedBox(height: 16),
          Card(
            child: Padding(
              padding: const EdgeInsets.all(20),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  const _SectionHeading(kicker: 'DEVICES', title: '可用设备'),
                  const SizedBox(height: 15),
                  for (final node in snapshot.nodes)
                    _NodeTile(
                      node: node,
                      selected: connection?.node.id == node.id,
                      loading: snapshot.phase == ClientPhase.connecting,
                      onConnect: () => controller.connect(node.id),
                    ),
                ],
              ),
            ),
          ),
          if (snapshot.error.isNotEmpty) ...[
            const SizedBox(height: 12),
            Text(
              snapshot.error,
              style: const TextStyle(color: Color(0xFFB84B43)),
            ),
          ],
        ],
      ),
    );
  }
}

class _FilesPage extends StatefulWidget {
  const _FilesPage({required this.snapshot, required this.fileTransfer});

  final ClientSnapshot snapshot;
  final FileTransferPort fileTransfer;

  @override
  State<_FilesPage> createState() => _FilesPageState();
}

class _FilesPageState extends State<_FilesPage> {
  StreamSubscription<TransferProgress>? subscription;
  TransferProgress? progress;
  String error = '';

  bool get busy {
    final state = progress?.state;
    return state != null &&
        state != 'completed' &&
        state != 'failed' &&
        state != 'cancelled';
  }

  @override
  void initState() {
    super.initState();
    subscription = widget.fileTransfer.progress.listen((value) {
      if (mounted) setState(() => progress = value);
    });
  }

  @override
  void didUpdateWidget(covariant _FilesPage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.fileTransfer == widget.fileTransfer) return;
    subscription?.cancel();
    subscription = widget.fileTransfer.progress.listen((value) {
      if (mounted) setState(() => progress = value);
    });
  }

  @override
  void dispose() {
    subscription?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final entries =
        widget.snapshot.connection?.catalog ?? const <CatalogEntry>[];
    final connected = widget.snapshot.phase == ClientPhase.connected;
    return _PageFrame(
      kicker: 'LIBRARY',
      title: '共享目录',
      connected: connected,
      trailing: FilledButton.icon(
        onPressed: connected && !busy ? _upload : null,
        icon: const Icon(Icons.upload_rounded),
        label: const Text('上传文件'),
      ),
      child: ListView(
        padding: const EdgeInsets.fromLTRB(28, 22, 28, 46),
        children: [
          if (progress != null) ...[
            _TransferProgressCard(
              progress: progress!,
              onCancel: busy
                  ? () => widget.fileTransfer.cancel(progress!.id)
                  : null,
            ),
            const SizedBox(height: 14),
          ],
          if (error.isNotEmpty) ...[
            Text(error, style: const TextStyle(color: Color(0xFFB84B43))),
            const SizedBox(height: 12),
          ],
          Card(
            child: Padding(
              padding: const EdgeInsets.all(20),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  _SectionHeading(
                    kicker: 'REMOTE STORAGE',
                    title: widget.snapshot.connection?.node.name ?? '尚未连接设备',
                  ),
                  const SizedBox(height: 16),
                  if (entries.isEmpty)
                    const _EmptyState(
                      icon: Icons.folder_open_rounded,
                      text: '连接设备后，这里会显示家庭共享目录',
                    )
                  else
                    for (final entry in entries)
                      _FileTile(
                        entry: entry,
                        onDownload: busy ? null : () => _download(entry),
                      ),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }

  Future<void> _upload() async {
    final selected = await openFile();
    if (selected == null) return;
    setState(() => error = '');
    try {
      await widget.fileTransfer.upload(
        localPath: selected.path,
        remoteName: selected.name,
      );
    } catch (caught) {
      if (mounted) setState(() => error = caught.toString());
    }
  }

  Future<void> _download(CatalogEntry entry) async {
    final location = await getSaveLocation(suggestedName: entry.name);
    if (location == null) return;
    setState(() => error = '');
    try {
      await widget.fileTransfer.download(
        remotePath: entry.path,
        localPath: location.path,
      );
    } catch (caught) {
      if (mounted) setState(() => error = caught.toString());
    }
  }
}

class _TerminalPage extends StatefulWidget {
  const _TerminalPage({required this.terminalFactory, required this.connected});

  final TerminalPortFactory terminalFactory;
  final bool connected;

  @override
  State<_TerminalPage> createState() => _TerminalPageState();
}

class _TerminalPageState extends State<_TerminalPage> {
  late final Terminal terminal = Terminal(maxLines: 5000);
  TerminalPort? adapter;
  StreamSubscription<Uint8List>? output;
  bool opening = false;
  bool running = false;

  @override
  void initState() {
    super.initState();
    terminal.write(
      'P2PeeR SSH terminal\r\nConnect a device, then open a secure shell.\r\n',
    );
    terminal.onOutput = (data) =>
        adapter?.write(Uint8List.fromList(utf8.encode(data)));
    terminal.onResize = (width, height, _, _) => adapter?.resize(width, height);
  }

  @override
  void dispose() {
    output?.cancel();
    adapter?.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return _PageFrame(
      kicker: 'P2P SSH',
      title: '远程终端',
      connected: running,
      trailing: FilledButton.icon(
        onPressed: !widget.connected || opening
            ? null
            : running
            ? _close
            : _open,
        icon: Icon(running ? Icons.close_rounded : Icons.terminal_rounded),
        label: Text(
          running
              ? '关闭终端'
              : opening
              ? '正在连接'
              : '打开终端',
        ),
      ),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(28, 22, 28, 34),
        child: DecoratedBox(
          decoration: BoxDecoration(
            color: const Color(0xFF06130F),
            borderRadius: BorderRadius.circular(20),
            boxShadow: const [
              BoxShadow(
                color: Color(0x22000000),
                blurRadius: 30,
                offset: Offset(0, 16),
              ),
            ],
          ),
          child: Column(
            children: [
              const _TerminalToolbar(),
              Expanded(
                child: Padding(
                  padding: const EdgeInsets.all(12),
                  child: TerminalView(
                    terminal,
                    autofocus: true,
                    backgroundOpacity: 0,
                    textStyle: const TerminalStyle(
                      fontSize: 13,
                      fontFamily: 'Menlo',
                    ),
                    theme: const TerminalTheme(
                      cursor: P2PeerColors.mint,
                      selection: Color(0x665B8A52),
                      foreground: Color(0xFFD7FBE3),
                      background: Color(0xFF06130F),
                      black: Color(0xFF06130F),
                      red: Color(0xFFEF7C6D),
                      green: Color(0xFF83D781),
                      yellow: Color(0xFFE4BD58),
                      blue: Color(0xFF65A6D8),
                      magenta: Color(0xFFD89ACB),
                      cyan: Color(0xFF68C7B2),
                      white: Color(0xFFD7FBE3),
                      brightBlack: Color(0xFF587266),
                      brightRed: Color(0xFFFFA198),
                      brightGreen: P2PeerColors.mint,
                      brightYellow: Color(0xFFFFD982),
                      brightBlue: Color(0xFF91C9F4),
                      brightMagenta: Color(0xFFF1BCE4),
                      brightCyan: Color(0xFF9EE7D5),
                      brightWhite: Colors.white,
                      searchHitBackground: Color(0xFF355847),
                      searchHitBackgroundCurrent: Color(0xFF6A8D42),
                      searchHitForeground: Colors.white,
                    ),
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Future<void> _open() async {
    final credentials = await showDialog<(String, String)>(
      context: context,
      builder: (context) => const _SshCredentialsDialog(),
    );
    if (credentials == null) return;
    setState(() => opening = true);
    final next = widget.terminalFactory(
      (type, fingerprint) =>
          _confirmHostKey(type, utf8.decode(fingerprint, allowMalformed: true)),
    );
    try {
      terminal.buffer.clear();
      terminal.write('Connecting through P2P DataChannel...\r\n');
      await next.open(
        username: credentials.$1,
        password: credentials.$2.isEmpty ? null : credentials.$2,
      );
      output = next.output.listen(
        (data) => terminal.write(utf8.decode(data, allowMalformed: true)),
      );
      adapter = next;
      if (mounted) setState(() => running = true);
    } catch (error) {
      terminal.write('\r\n\x1b[31m$error\x1b[0m\r\n');
      await next.close();
    } finally {
      if (mounted) setState(() => opening = false);
    }
  }

  Future<void> _close() async {
    await output?.cancel();
    await adapter?.close();
    output = null;
    adapter = null;
    terminal.write('\r\nSession closed.\r\n');
    if (mounted) setState(() => running = false);
  }

  Future<bool> _confirmHostKey(String type, String fingerprint) async {
    if (!mounted) return false;
    return await showDialog<bool>(
          context: context,
          builder: (context) => AlertDialog(
            title: const Text('确认远端主机密钥'),
            content: SelectableText('$type\n$fingerprint'),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(context, false),
                child: const Text('拒绝'),
              ),
              FilledButton(
                onPressed: () => Navigator.pop(context, true),
                child: const Text('本次信任'),
              ),
            ],
          ),
        ) ??
        false;
  }
}

class _PageFrame extends StatelessWidget {
  const _PageFrame({
    required this.kicker,
    required this.title,
    required this.connected,
    required this.child,
    this.trailing,
  });

  final String kicker;
  final String title;
  final bool connected;
  final Widget child;
  final Widget? trailing;

  @override
  Widget build(BuildContext context) {
    return Column(
      children: [
        Container(
          padding: const EdgeInsets.fromLTRB(30, 22, 30, 18),
          decoration: const BoxDecoration(
            color: Color(0xCCF7F8F3),
            border: Border(bottom: BorderSide(color: P2PeerColors.line)),
          ),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    _Kicker(kicker),
                    const SizedBox(height: 6),
                    Text(title, style: Theme.of(context).textTheme.titleLarge),
                  ],
                ),
              ),
              if (trailing != null) ...[trailing!, const SizedBox(width: 12)],
              _StatusPill(connected: connected),
            ],
          ),
        ),
        Expanded(child: child),
      ],
    );
  }
}

class _ConnectionHero extends StatelessWidget {
  const _ConnectionHero({required this.snapshot});
  final ClientSnapshot snapshot;

  @override
  Widget build(BuildContext context) {
    final node = snapshot.connection?.node;
    return Card(
      child: Container(
        constraints: const BoxConstraints(minHeight: 160),
        padding: const EdgeInsets.all(24),
        decoration: BoxDecoration(
          borderRadius: BorderRadius.circular(22),
          gradient: const LinearGradient(
            colors: [P2PeerColors.paper, P2PeerColors.mintPale],
          ),
        ),
        child: Row(
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  const _Kicker('PRIVATE MESH'),
                  const SizedBox(height: 12),
                  Text(
                    node == null ? '连接你的家庭节点' : '已连接 ${node.name}',
                    style: Theme.of(context).textTheme.headlineMedium,
                  ),
                  const SizedBox(height: 7),
                  Text(
                    node == null
                        ? '选择一台在线设备以建立端到端数据通道。'
                        : '目录、文件和 SSH 通道已经在同一 P2P 会话中就绪。',
                    style: const TextStyle(color: P2PeerColors.quiet),
                  ),
                ],
              ),
            ),
            const SizedBox(width: 20),
            _MeshGraphic(online: node != null),
          ],
        ),
      ),
    );
  }
}

class _NodeTile extends StatelessWidget {
  const _NodeTile({
    required this.node,
    required this.selected,
    required this.loading,
    required this.onConnect,
  });
  final PeerNode node;
  final bool selected;
  final bool loading;
  final VoidCallback onConnect;

  @override
  Widget build(BuildContext context) {
    return Container(
      margin: const EdgeInsets.only(bottom: 9),
      padding: const EdgeInsets.all(13),
      decoration: BoxDecoration(
        color: selected ? P2PeerColors.mintPale : const Color(0xFFF1F3EC),
        borderRadius: BorderRadius.circular(16),
        border: Border.all(
          color: selected ? const Color(0xFFB5D986) : Colors.transparent,
        ),
      ),
      child: Row(
        children: [
          Container(
            width: 44,
            height: 44,
            decoration: BoxDecoration(
              color: Colors.white,
              borderRadius: BorderRadius.circular(13),
            ),
            child: const Icon(Icons.dns_outlined, color: Color(0xFF315E4C)),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Flexible(
                      child: Text(
                        node.name,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(fontWeight: FontWeight.w700),
                      ),
                    ),
                    const SizedBox(width: 7),
                    Container(
                      width: 7,
                      height: 7,
                      decoration: BoxDecoration(
                        color: node.isOnline
                            ? const Color(0xFF58A83F)
                            : Colors.grey,
                        shape: BoxShape.circle,
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 3),
                Text(
                  '${node.id} · ${node.runtime}',
                  style: const TextStyle(
                    color: P2PeerColors.quiet,
                    fontSize: 11,
                  ),
                ),
              ],
            ),
          ),
          IconButton(
            onPressed: loading || !node.isOnline ? null : onConnect,
            icon: loading && !selected
                ? const SizedBox.square(
                    dimension: 17,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  )
                : Icon(
                    selected ? Icons.hub_rounded : Icons.arrow_forward_rounded,
                  ),
          ),
        ],
      ),
    );
  }
}

class _TransferProgressCard extends StatelessWidget {
  const _TransferProgressCard({required this.progress, this.onCancel});

  final TransferProgress progress;
  final VoidCallback? onCancel;

  @override
  Widget build(BuildContext context) {
    final fraction = progress.bytesTotal == 0
        ? 0.0
        : (progress.bytesDone / progress.bytesTotal).clamp(0.0, 1.0);
    final direction = progress.direction == TransferDirection.upload
        ? '正在上传'
        : '正在下载';
    return Card(
      color: P2PeerColors.forest,
      child: Padding(
        padding: const EdgeInsets.all(20),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      const _Kicker('P2P TRANSFER', light: true),
                      const SizedBox(height: 7),
                      Text(
                        '$direction · ${progress.name}',
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(
                          color: Colors.white,
                          fontWeight: FontWeight.w700,
                        ),
                      ),
                    ],
                  ),
                ),
                if (onCancel != null)
                  TextButton(onPressed: onCancel, child: const Text('取消')),
              ],
            ),
            const SizedBox(height: 14),
            LinearProgressIndicator(
              value: fraction,
              minHeight: 7,
              borderRadius: BorderRadius.circular(99),
              backgroundColor: const Color(0x334D6B60),
              color: P2PeerColors.mint,
            ),
            const SizedBox(height: 10),
            Text(
              '${_formatBytes(progress.bytesDone)} / ${_formatBytes(progress.bytesTotal)}  ·  ${_formatBytes(progress.bytesPerSecond)}/s  ·  ${progress.state}',
              style: const TextStyle(color: Color(0xFFA8C0B5), fontSize: 11),
            ),
            if (progress.direction == TransferDirection.upload &&
                progress.state == 'completed' &&
                progress.savedPath != null &&
                progress.savedPath!.isNotEmpty) ...[
              const SizedBox(height: 8),
              SelectableText(
                '家庭节点保存路径：${progress.savedPath}',
                style: const TextStyle(color: Color(0xFFD7FBE3), fontSize: 11),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

class _FileTile extends StatelessWidget {
  const _FileTile({required this.entry, required this.onDownload});
  final CatalogEntry entry;
  final VoidCallback? onDownload;

  @override
  Widget build(BuildContext context) {
    return Container(
      margin: const EdgeInsets.only(bottom: 9),
      padding: const EdgeInsets.all(13),
      decoration: BoxDecoration(
        color: const Color(0xFFF1F3EC),
        borderRadius: BorderRadius.circular(16),
      ),
      child: Row(
        children: [
          Container(
            width: 44,
            height: 44,
            decoration: BoxDecoration(
              color: Colors.white,
              borderRadius: BorderRadius.circular(13),
            ),
            child: Icon(
              entry.kind == 'audio'
                  ? Icons.graphic_eq_rounded
                  : Icons.play_arrow_rounded,
              color: const Color(0xFF315E4C),
            ),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  entry.name,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(fontWeight: FontWeight.w700),
                ),
                const SizedBox(height: 3),
                Text(
                  '${entry.container.toUpperCase()} · ${_formatBytes(entry.sizeBytes)} · ${entry.playback.preferredDelivery}',
                  style: const TextStyle(
                    color: P2PeerColors.quiet,
                    fontSize: 11,
                  ),
                ),
              ],
            ),
          ),
          IconButton(
            onPressed: onDownload,
            icon: const Icon(Icons.download_rounded),
            tooltip: '下载到本机',
          ),
        ],
      ),
    );
  }
}

class _SshCredentialsDialog extends StatefulWidget {
  const _SshCredentialsDialog();

  @override
  State<_SshCredentialsDialog> createState() => _SshCredentialsDialogState();
}

class _SshCredentialsDialogState extends State<_SshCredentialsDialog> {
  final username = TextEditingController(text: 'z');
  final password = TextEditingController();

  @override
  void dispose() {
    username.dispose();
    password.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Text('打开 P2P SSH'),
      content: SizedBox(
        width: 360,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              controller: username,
              decoration: const InputDecoration(labelText: 'SSH 用户名'),
            ),
            const SizedBox(height: 12),
            TextField(
              controller: password,
              obscureText: true,
              decoration: const InputDecoration(labelText: '密码（使用密钥时留空）'),
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('取消'),
        ),
        FilledButton(
          onPressed: () =>
              Navigator.pop(context, (username.text.trim(), password.text)),
          child: const Text('连接'),
        ),
      ],
    );
  }
}

class _Wordmark extends StatelessWidget {
  const _Wordmark({this.light = false});
  final bool light;

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      Icon(
        Icons.hub_rounded,
        color: light ? P2PeerColors.mint : P2PeerColors.forest,
        size: 29,
      ),
      const SizedBox(width: 10),
      Text(
        'P2PeeR',
        style: TextStyle(
          color: light ? Colors.white : P2PeerColors.ink,
          fontWeight: FontWeight.w800,
          fontSize: 20,
          letterSpacing: -1,
        ),
      ),
    ],
  );
}

class _Kicker extends StatelessWidget {
  const _Kicker(this.text, {this.light = false});
  final String text;
  final bool light;

  @override
  Widget build(BuildContext context) => Text(
    text,
    style: TextStyle(
      color: light ? P2PeerColors.mint : const Color(0xFF6A8177),
      fontSize: 10,
      fontWeight: FontWeight.w800,
      letterSpacing: 1.7,
    ),
  );
}

class _NavItem extends StatelessWidget {
  const _NavItem({
    required this.icon,
    required this.label,
    required this.selected,
    required this.onTap,
  });
  final IconData icon;
  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.only(bottom: 6),
    child: Material(
      color: selected
          ? Colors.white.withValues(alpha: .08)
          : Colors.transparent,
      borderRadius: BorderRadius.circular(13),
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(13),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 13, vertical: 12),
          child: Row(
            children: [
              Icon(
                icon,
                size: 19,
                color: selected ? P2PeerColors.mint : const Color(0xFF759187),
              ),
              const SizedBox(width: 12),
              Text(
                label,
                style: TextStyle(
                  color: selected ? Colors.white : const Color(0xFF759187),
                  fontWeight: FontWeight.w700,
                  fontSize: 13,
                ),
              ),
            ],
          ),
        ),
      ),
    ),
  );
}

class _SecurityTile extends StatelessWidget {
  const _SecurityTile();

  @override
  Widget build(BuildContext context) => Container(
    padding: const EdgeInsets.all(13),
    decoration: BoxDecoration(
      color: P2PeerColors.mint.withValues(alpha: .05),
      borderRadius: BorderRadius.circular(14),
      border: Border.all(color: P2PeerColors.mint.withValues(alpha: .14)),
    ),
    child: const Row(
      children: [
        Icon(Icons.verified_user_outlined, color: P2PeerColors.mint, size: 19),
        SizedBox(width: 10),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                '端到端通道',
                style: TextStyle(
                  color: Colors.white,
                  fontWeight: FontWeight.w700,
                  fontSize: 11,
                ),
              ),
              Text(
                '家庭端口未公开',
                style: TextStyle(color: Color(0xFF729085), fontSize: 9),
              ),
            ],
          ),
        ),
      ],
    ),
  );
}

class _StatusPill extends StatelessWidget {
  const _StatusPill({required this.connected});
  final bool connected;

  @override
  Widget build(BuildContext context) => Container(
    padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 8),
    decoration: BoxDecoration(
      color: connected ? const Color(0xFFE1F6D1) : const Color(0xFFE3E7DF),
      borderRadius: BorderRadius.circular(99),
    ),
    child: Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Container(
          width: 7,
          height: 7,
          decoration: BoxDecoration(
            color: connected ? const Color(0xFF58A83F) : Colors.grey,
            shape: BoxShape.circle,
          ),
        ),
        const SizedBox(width: 7),
        Text(
          connected ? 'P2P 已连接' : '等待连接',
          style: const TextStyle(fontSize: 10, fontWeight: FontWeight.w700),
        ),
      ],
    ),
  );
}

class _SectionHeading extends StatelessWidget {
  const _SectionHeading({required this.kicker, required this.title});
  final String kicker;
  final String title;

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      _Kicker(kicker),
      const SizedBox(height: 6),
      Text(title, style: Theme.of(context).textTheme.titleLarge),
    ],
  );
}

class _MetricCard extends StatelessWidget {
  const _MetricCard({
    required this.width,
    required this.icon,
    required this.value,
    required this.label,
  });
  final double width;
  final IconData icon;
  final String value;
  final String label;

  @override
  Widget build(BuildContext context) => SizedBox(
    width: width,
    child: Card(
      child: Padding(
        padding: const EdgeInsets.all(20),
        child: Row(
          children: [
            Icon(icon, color: const Color(0xFF719A3A)),
            const SizedBox(width: 14),
            Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(value, style: Theme.of(context).textTheme.titleLarge),
                Text(
                  label,
                  style: const TextStyle(
                    color: P2PeerColors.quiet,
                    fontSize: 11,
                  ),
                ),
              ],
            ),
          ],
        ),
      ),
    ),
  );
}

class _MeshGraphic extends StatelessWidget {
  const _MeshGraphic({required this.online});
  final bool online;

  @override
  Widget build(BuildContext context) => Row(
    children: [
      _MeshNode(color: P2PeerColors.mint),
      const SizedBox(width: 34, child: Divider()),
      Container(
        width: 13,
        height: 13,
        decoration: BoxDecoration(
          color: online ? P2PeerColors.mint : Colors.grey.shade300,
          shape: BoxShape.circle,
        ),
      ),
      const SizedBox(width: 34, child: Divider()),
      const _MeshNode(color: Colors.white),
    ],
  );
}

class _MeshNode extends StatelessWidget {
  const _MeshNode({required this.color});
  final Color color;

  @override
  Widget build(BuildContext context) => Container(
    width: 28,
    height: 28,
    decoration: BoxDecoration(
      color: color,
      shape: BoxShape.circle,
      border: Border.all(color: P2PeerColors.forest, width: 7),
    ),
  );
}

class _OrbitGraphic extends StatelessWidget {
  const _OrbitGraphic();

  @override
  Widget build(BuildContext context) => Container(
    width: 430,
    height: 430,
    decoration: BoxDecoration(
      shape: BoxShape.circle,
      border: Border.all(color: P2PeerColors.mint.withValues(alpha: .17)),
      boxShadow: [
        BoxShadow(
          spreadRadius: 75,
          color: P2PeerColors.mint.withValues(alpha: .02),
        ),
        BoxShadow(
          spreadRadius: 150,
          color: P2PeerColors.mint.withValues(alpha: .012),
        ),
      ],
    ),
  );
}

class _TerminalToolbar extends StatelessWidget {
  const _TerminalToolbar();

  @override
  Widget build(BuildContext context) => Container(
    height: 38,
    padding: const EdgeInsets.symmetric(horizontal: 14),
    decoration: const BoxDecoration(
      color: Color(0xFF081A15),
      borderRadius: BorderRadius.vertical(top: Radius.circular(20)),
    ),
    child: const Row(
      children: [
        _WindowDot(Color(0xFFEF7C6D)),
        SizedBox(width: 7),
        _WindowDot(Color(0xFFE4BD58)),
        SizedBox(width: 7),
        _WindowDot(Color(0xFF7FCF7D)),
        Spacer(),
        Text(
          'p2peer-secure-shell',
          style: TextStyle(
            color: Color(0xFF5E7E72),
            fontFamily: 'Menlo',
            fontSize: 10,
          ),
        ),
      ],
    ),
  );
}

class _WindowDot extends StatelessWidget {
  const _WindowDot(this.color);
  final Color color;
  @override
  Widget build(BuildContext context) => Container(
    width: 8,
    height: 8,
    decoration: BoxDecoration(color: color, shape: BoxShape.circle),
  );
}

class _EmptyState extends StatelessWidget {
  const _EmptyState({required this.icon, required this.text});
  final IconData icon;
  final String text;
  @override
  Widget build(BuildContext context) => SizedBox(
    height: 260,
    child: Center(
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(icon, size: 34, color: P2PeerColors.quiet),
          const SizedBox(height: 12),
          Text(text, style: const TextStyle(color: P2PeerColors.quiet)),
        ],
      ),
    ),
  );
}

String _formatBytes(int bytes) {
  if (bytes < 1024) return '$bytes B';
  if (bytes < 1024 * 1024) return '${(bytes / 1024).toStringAsFixed(1)} KiB';
  if (bytes < 1024 * 1024 * 1024) {
    return '${(bytes / (1024 * 1024)).toStringAsFixed(1)} MiB';
  }
  return '${(bytes / (1024 * 1024 * 1024)).toStringAsFixed(1)} GiB';
}
