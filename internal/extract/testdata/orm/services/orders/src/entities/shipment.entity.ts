import { Column, Entity, PrimaryGeneratedColumn } from 'typeorm'

@Entity()
export class Shipment {
  @PrimaryGeneratedColumn()
  id: number

  @Column()
  carrier: string
}
