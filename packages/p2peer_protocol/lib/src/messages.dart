const controlHelloType = 'control.hello';
const catalogListRequestType = 'catalog.list.request';
const catalogListResponseType = 'catalog.list.response';
const catalogErrorType = 'catalog.error';

const fileOpenRequestType = 'file.open.request';
const fileOpenAcceptedType = 'file.open.accepted';
const fileAckType = 'file.ack';
const fileFinishType = 'file.finish';
const fileCompleteType = 'file.complete';
const fileCancelType = 'file.cancel';
const fileErrorType = 'file.error';

const sshOpenRequestType = 'ssh.open.request';
const sshOpenAcceptedType = 'ssh.open.accepted';
const sshCloseType = 'ssh.close';
const sshErrorType = 'ssh.error';

const catalogListDefaultLimit = 100;
const controlRoleDesktop = 'desktop';

Map<String, Object?> controlHelloPayload({
  required String peerId,
  int protocolVersion = 1,
}) => {
  'role': controlRoleDesktop,
  'protocol_version': protocolVersion,
  'peer_id': peerId,
};

Map<String, Object?> catalogListPayload({
  String path = '/',
  int limit = catalogListDefaultLimit,
}) => {'path': path, 'limit': limit};
