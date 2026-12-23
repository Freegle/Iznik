export function icon(stdmsg) {
  switch (stdmsg.action) {
    case 'Approve':
      return 'check'
    case 'Reject':
      return 'times'
    case 'Leave':
    case 'Leave Approved Message':
    case 'Leave Approved Member':
      return 'envelope'
    case 'Delete':
    case 'Delete Approved Message':
    case 'Delete Approved Member':
      return 'trash-alt'
    case 'Edit':
    case 'Edit and Message':
      return 'pen'
    case 'Hold Message':
      return 'pause'
    default:
      return 'check'
  }
}

export function variant(stdmsg) {
  switch (stdmsg.action) {
    case 'Approve':
      return 'primary'
    case 'Reject':
      return 'warning'
    case 'Leave':
    case 'Leave Approved Message':
    case 'Leave Approved Member':
      return 'primary'
    case 'Delete':
    case 'Delete Approved Message':
    case 'Delete Approved Member':
      return 'danger'
    case 'Edit':
    case 'Edit and Message':
      return 'primary'
    case 'Hold Message':
      // Amber is what the rejects use. Holding a post keeps it, so it belongs
      // with the greens; sorted alphabetically it otherwise ran into the block
      // of rejects and got picked by mistake. The pause icon still tells them
      // apart from the plain leaves.
      return 'primary'
    default:
      return 'white'
  }
}
