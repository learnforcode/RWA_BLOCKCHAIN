use anchor_lang::prelude::*;

/// Raw settlement account. No Anchor discriminator: workers read these bytes directly.
///
/// ```text
/// settlement_id: 16 bytes
/// mint:          32 bytes
/// source:        32 bytes
/// destination:   32 bytes
/// amount_raw:     8 bytes little-endian
/// slot:           8 bytes little-endian
/// ```
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Settlement {
    pub settlement_id: [u8; 16],
    pub mint: Pubkey,
    pub source: Pubkey,
    pub destination: Pubkey,
    pub amount_raw: u64,
    pub slot: u64,
}

impl Settlement {
    pub const LEN: usize = 16 + 32 + 32 + 32 + 8 + 8;

    pub fn pack_into(&self, dst: &mut [u8]) -> Result<()> {
        if dst.len() != Self::LEN {
            return Err(ProgramError::InvalidAccountData.into());
        }
        dst[0..16].copy_from_slice(&self.settlement_id);
        dst[16..48].copy_from_slice(self.mint.as_ref());
        dst[48..80].copy_from_slice(self.source.as_ref());
        dst[80..112].copy_from_slice(self.destination.as_ref());
        dst[112..120].copy_from_slice(&self.amount_raw.to_le_bytes());
        dst[120..128].copy_from_slice(&self.slot.to_le_bytes());
        Ok(())
    }

    pub fn unpack(src: &[u8]) -> Result<Self> {
        if src.len() != Self::LEN {
            return Err(ProgramError::InvalidAccountData.into());
        }
        let mut settlement_id = [0u8; 16];
        settlement_id.copy_from_slice(&src[0..16]);
        Ok(Self {
            settlement_id,
            mint: pubkey_at(src, 16)?,
            source: pubkey_at(src, 48)?,
            destination: pubkey_at(src, 80)?,
            amount_raw: u64::from_le_bytes(src[112..120].try_into().unwrap()),
            slot: u64::from_le_bytes(src[120..128].try_into().unwrap()),
        })
    }
}

pub fn format_settlement_id(id: &[u8; 16]) -> String {
    format!(
        "{:02x}{:02x}{:02x}{:02x}-{:02x}{:02x}-{:02x}{:02x}-{:02x}{:02x}-{:02x}{:02x}{:02x}{:02x}{:02x}{:02x}",
        id[0], id[1], id[2], id[3], id[4], id[5], id[6], id[7], id[8], id[9], id[10], id[11],
        id[12], id[13], id[14], id[15]
    )
}

fn pubkey_at(src: &[u8], offset: usize) -> Result<Pubkey> {
    let bytes: [u8; 32] = src[offset..offset + 32]
        .try_into()
        .map_err(|_| ProgramError::InvalidAccountData)?;
    Ok(Pubkey::new_from_array(bytes))
}
